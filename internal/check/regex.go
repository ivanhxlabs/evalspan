package check

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/dlclark/regexp2/v2"
	"github.com/dlclark/regexp2/v2/syntax"

	"github.com/ivanhxlabs/evalspan/internal/events"
)

const (
	regexTotalTime    = 10 * time.Second
	regexBacktracking = 10_000_000
)

type Regex struct {
	Base
	Target  Target `json:"target"`
	Pattern string `json:"pattern"`
	Flags   string `json:"flags,omitempty"`
	Match   string `json:"match"`

	count       int
	traceSuffix int
	compiled    *regexp2.Regexp
	preparation time.Duration
}

type Target struct {
	Trace        bool
	CreatedPaths bool
	File         string
}

func (t Target) MarshalJSON() ([]byte, error) {
	if t.Trace {
		return json.Marshal("trace")
	}
	if t.CreatedPaths {
		return json.Marshal("files")
	}
	if t.File == "" {
		return json.Marshal("last_message")
	}
	return json.Marshal(map[string]string{"source": "file", "path": t.File})
}

type RegexOptions struct {
	Name, Category string
	Actor          string
	Weight         float64
	Arm            string
	Pattern        string
	Flags          string
	Match          string
	Target         Target
}

func NewRegex(o RegexOptions) (Regex, error) {
	r := Regex{Base: Base{Name: o.Name, Type: "regex", Category: o.Category, Actor: o.Actor, Weight: o.Weight, Arm: o.Arm}, Target: o.Target, Pattern: o.Pattern, Flags: o.Flags, Match: o.Match}
	match := o.Match
	if r.Target.File != "" {
		if err := CheckRelative(r.Target.File, false); err != nil {
			return Regex{}, fmt.Errorf("target path %w", err)
		}
	}
	switch {
	case match == "contains", match == "not_contains":
	case strings.HasPrefix(match, "count:"):
		n, err := strconv.Atoi(strings.TrimPrefix(match, "count:"))
		if err != nil || n < 0 || strconv.Itoa(n) != strings.TrimPrefix(match, "count:") {
			return Regex{}, fmt.Errorf("match %q must be contains, not_contains or count:N with N a whole number", match)
		}
		r.count = n
	default:
		return Regex{}, fmt.Errorf("match %q must be contains, not_contains or count:N", match)
	}
	r.Expected = r.expected()
	start := time.Now()
	opts, err := jsOptions(r.Flags)
	if err != nil {
		return Regex{}, err
	}
	r.compiled, err = compileJSRegex(r.Pattern, opts)
	if err != nil {
		return Regex{}, err
	}
	if r.Target.Trace {
		tree, err := syntax.Parse(r.compiled.String(), syntax.ParseOptions{RegexOptions: syntax.RegexOptions(opts)})
		if err != nil {
			return Regex{}, fmt.Errorf("analyzing trace pattern: %w", err)
		}
		r.traceSuffix = requiredSuffix(tree.Root)
	}
	r.preparation = time.Since(start)
	return r, nil
}

func (r Regex) subject() string {
	if r.Target.Trace {
		return "the trace"
	}
	if r.Target.CreatedPaths {
		return "the list of files created during the trial"
	}
	if r.Target.File != "" {
		return "the file " + r.Target.File
	}
	if r.Actor != "" {
		return "the final answer by " + r.Actor
	}
	return "the final answer"
}

func (r Regex) Reads() Capability {
	if r.Target.Trace {
		return Trace
	}
	if r.Target.File != "" || r.Target.CreatedPaths {
		return Files
	}
	return Answer
}

func (r Regex) expected() string {
	pattern := "/" + r.Pattern + "/" + r.Flags
	switch r.Match {
	case "not_contains":
		return r.subject() + " doesn't match " + pattern
	case "contains":
		return r.subject() + " matches " + pattern
	default:
		return fmt.Sprintf("%s matches %s exactly %d times", r.subject(), pattern, r.count)
	}
}

func jsOptions(flags string) (regexp2.RegexOptions, error) {
	opts := regexp2.ECMAScript
	for _, f := range flags {
		switch f {
		case 'i':
			opts |= regexp2.IgnoreCase
		case 'm':
			opts |= regexp2.Multiline
		case 's':
			opts |= regexp2.Singleline
		case 'g':
		default:
			return 0, fmt.Errorf("flag %q isn't supported; use i, m, s or g", f)
		}
	}
	if strings.Count(flags, "")-1 != len(uniqueRunes(flags)) {
		return 0, fmt.Errorf("flags %q repeat a flag", flags)
	}
	return opts, nil
}

func compileJSRegex(pattern string, opts regexp2.RegexOptions) (*regexp2.Regexp, error) {
	re, err := regexp2.Compile(splitAstral(pattern), opts, regexp2.OptionMaxBacktrackingStackSize(regexBacktracking))
	if err != nil {
		return nil, errors.New("pattern isn't a valid JavaScript regular expression")
	}
	return re, nil
}

func requiredSuffix(node *syntax.RegexNode) int {
	switch node.T {
	case syntax.NtEnd, syntax.NtEol, syntax.NtBoundary, syntax.NtNonboundary, syntax.NtECMABoundary, syntax.NtNonECMABoundary:
		return 1
	case syntax.NtEndZ:
		return 2
	case syntax.NtNegLook:
		if node.Options&syntax.RightToLeft == 0 {
			body := node.Children[0]
			switch body.T {
			case syntax.NtOne, syntax.NtNotone, syntax.NtSet, syntax.NtMulti:
				return body.ComputeMinLength()
			default:
				return math.MaxInt
			}
		}
	}
	need := 0
	for _, child := range node.Children {
		if node.T == syntax.NtConcatenate && node.Options&syntax.RightToLeft == 0 && need > 0 {
			need = max(0, need-child.ComputeMinLength())
		}
		need = max(need, requiredSuffix(child))
	}
	if node.T == syntax.NtPosLook && node.Options&syntax.RightToLeft == 0 && need > 0 {
		return math.MaxInt
	}
	return need
}

func (r Regex) Decide(ev Evidence) Decision {
	if r.Target.Trace {
		return r.decideTrace(ev)
	}
	if r.Target.CreatedPaths {
		return r.decideCreatedPaths(ev)
	}
	if r.Target.File != "" {
		return r.decideFile(ev)
	}
	if r.Actor != "" && !ev.HasCapability(Agents) {
		return Decision{Outcome: Inconclusive, Seen: "no agents capability", Reason: `the adapter doesn't claim the agents capability, which "actor" needs`}
	}
	if !ev.HasCapability(Answer) {
		return Decision{Outcome: Inconclusive, Seen: "no answer capability", Reason: "the adapter doesn't claim the answer capability, so the final answer can't decide this check"}
	}
	if r.Actor != "" && r.Actor != events.Caller {
		return r.decideActorMessages(ev)
	}
	if ev.Answer == nil {
		return Decision{Outcome: Inconclusive, Seen: "no final answer", Reason: "no final answer was reported, so the pattern couldn't be looked for"}
	}
	d := r.decideText(*ev.Answer, ev)
	if r.Actor == events.Caller {
		d.Seen = "the final answer by caller: " + excerpt(*ev.Answer)
	} else {
		d.Seen = "the final answer: " + excerpt(*ev.Answer)
	}
	return d
}

func (r Regex) decideActorMessages(ev Evidence) Decision {
	deadline := time.Now().Add(regexTotalTime - r.preparation)
	timeout := Decision{Outcome: GraderError, Seen: "checking final answers by " + r.Actor, Reason: fmt.Sprintf("the pattern took longer than %s in total", regexTotalTime)}
	copies := ev.Agents.VerifiedCopies(r.Actor)

	type copyAnswer struct {
		id         string
		seenFinals []string
		distinct   map[string]bool
		reason     string
	}
	answers := make(map[string]*copyAnswer, len(copies))
	for _, id := range copies {
		if time.Until(deadline) <= 0 {
			return timeout
		}
		answers[id] = &copyAnswer{id: id, distinct: make(map[string]bool)}
	}
	var uncertainReasons []string
	seenReason := map[string]bool{}
	addReason := func(reason string) {
		if reason != "" && !seenReason[reason] {
			seenReason[reason] = true
			uncertainReasons = append(uncertainReasons, reason)
		}
	}
	if unverified, reason := ev.Agents.HasUnverifiedPossible(r.Actor); unverified {
		addReason(reason)
	}
	for _, msg := range ev.Messages {
		if time.Until(deadline) <= 0 {
			return timeout
		}
		st, reason := ev.Agents.Match(msg.Agent, msg.Seq, r.Actor)
		if st == actorNo {
			continue
		}
		if st == actorUncertain {
			if msg.Final == nil || *msg.Final {
				addReason(reason)
			}
			continue
		}
		ca := answers[*msg.Agent]
		if msg.Final == nil {
			if ca.reason == "" {
				ca.reason = fmt.Sprintf("agent %q omitted whether a message was final", ca.id)
			}
			continue
		}
		if !*msg.Final {
			continue
		}
		if msg.Text == nil {
			if ca.reason == "" {
				ca.reason = fmt.Sprintf("agent %q emitted a final message without text", ca.id)
			}
			continue
		}
		t := *msg.Text
		if ca.distinct[t] {
			continue
		}
		ca.distinct[t] = true
		ca.seenFinals = append(ca.seenFinals, t)
		if len(ca.seenFinals) > 1 && ca.reason == "" {
			ca.reason = fmt.Sprintf("agent %q reported conflicting final answers", ca.id)
		}
	}

	if time.Until(deadline) <= 0 {
		return timeout
	}
	if !ev.AttemptComplete {
		addReason(ev.AttemptIncompleteReason)
	}
	if len(copies) == 0 {
		if len(uncertainReasons) > 0 {
			return Decision{Outcome: Inconclusive, Seen: fmt.Sprintf("no verified agent %q was observed", r.Actor), Reason: strings.Join(uncertainReasons, "; ")}
		}
		return Decision{
			Outcome: Inconclusive,
			Seen:    fmt.Sprintf("agent %q never ran", r.Actor),
			Reason:  fmt.Sprintf("agent %q never ran during the trial, so it has no final answer", r.Actor),
		}
	}

	confirmedMatches := 0
	maxSeenMatches := 0
	complete := len(uncertainReasons) == 0
	var seenParts []string
	for _, id := range copies {
		if time.Until(deadline) <= 0 {
			return timeout
		}
		ca := answers[id]
		if ca.reason != "" {
			complete = false
			addReason(ca.reason)
			if len(ca.seenFinals) > 0 {
				seenParts = append(seenParts, id+": "+excerpt(ca.seenFinals[0])+" (undecided)")
			} else {
				seenParts = append(seenParts, id+": undecided")
			}
			copyMax := 0
			for _, txt := range ca.seenFinals {
				re := *r.compiled
				n, err := countMatches(&re, txt, r.Match == "contains", 0, deadline)
				if err != nil {
					return Decision{Outcome: GraderError, Seen: fmt.Sprintf("the final answer by %s: %s", r.Actor, strings.Join(seenParts, "; ")), Reason: err.Error()}
				}
				if n > copyMax {
					copyMax = n
				}
			}
			maxSeenMatches += copyMax
			continue
		}
		if len(ca.seenFinals) == 0 {
			complete = false
			addReason(fmt.Sprintf("agent %q reported no final answer", id))
			seenParts = append(seenParts, id+": no final answer")
			continue
		}
		text := ca.seenFinals[0]
		seenParts = append(seenParts, id+": "+excerpt(text))
		re := *r.compiled
		n, err := countMatches(&re, text, r.Match == "contains", 0, deadline)
		if err != nil {
			return Decision{Outcome: GraderError, Seen: fmt.Sprintf("the final answer by %s: %s", r.Actor, strings.Join(seenParts, "; ")), Reason: err.Error()}
		}
		confirmedMatches += n
		maxSeenMatches += n
	}
	seen := fmt.Sprintf("the final answer by %s: %s", r.Actor, strings.Join(seenParts, "; "))
	if time.Until(deadline) <= 0 {
		return timeout
	}
	in := " in " + r.subject()
	switch r.Match {
	case "contains":
		if confirmedMatches > 0 {
			return Decision{Outcome: Passed, Seen: seen, Reason: "the pattern was found" + in}
		}
		if !complete {
			return Decision{Outcome: Inconclusive, Seen: seen, Reason: strings.Join(uncertainReasons, "; ")}
		}
		n := 0
		return Decision{Outcome: Failed, Matches: &n, Seen: seen, Reason: "the pattern wasn't found" + in}
	case "not_contains":
		if maxSeenMatches > 0 {
			n := maxSeenMatches
			return Decision{Outcome: Failed, Matches: &n, Seen: seen, Reason: fmt.Sprintf("the pattern was found %d times%s, and it must not appear", maxSeenMatches, in)}
		}
		if !complete {
			return Decision{Outcome: Inconclusive, Seen: seen, Reason: strings.Join(uncertainReasons, "; ")}
		}
		n := 0
		return Decision{Outcome: Passed, Matches: &n, Seen: seen, Reason: "the pattern wasn't found" + in + ", as required"}
	default:
		if maxSeenMatches > r.count {
			n := maxSeenMatches
			return Decision{Outcome: Failed, Matches: &n, Seen: seen, Reason: fmt.Sprintf("the pattern was found %d times%s, and exactly %d were required", maxSeenMatches, in, r.count)}
		}
		if !complete {
			return Decision{Outcome: Inconclusive, Seen: seen, Reason: strings.Join(uncertainReasons, "; ")}
		}
		n := confirmedMatches
		if confirmedMatches == r.count {
			return Decision{Outcome: Passed, Matches: &n, Seen: seen, Reason: fmt.Sprintf("the pattern was found %d times%s, and exactly %d were required", confirmedMatches, in, r.count)}
		}
		return Decision{Outcome: Failed, Matches: &n, Seen: seen, Reason: fmt.Sprintf("the pattern was found %d times%s, and exactly %d were required", confirmedMatches, in, r.count)}
	}
}

func (r Regex) decideTrace(ev Evidence) Decision {
	if !ev.HasCapability(Trace) {
		return Decision{Outcome: Inconclusive, Seen: "no trace capability", Reason: "the adapter doesn't claim the trace capability, so the saved harness output can't decide this check"}
	}
	if ev.TraceErr != nil {
		return Decision{Outcome: GraderError, Seen: "the trace couldn't be read", Reason: ev.TraceErr.Error()}
	}
	if ev.Trace == nil {
		return Decision{Outcome: Inconclusive, Seen: "no trace", Reason: "no saved harness output was available to search"}
	}
	d := r.decideText(*ev.Trace, ev)
	d.Seen = "the trace: " + excerpt(*ev.Trace)
	return d
}

func (r Regex) decideCreatedPaths(ev Evidence) Decision {
	if ev.Workspace == nil || ev.Workspace.Created == nil {
		return Decision{Outcome: GraderError, Seen: "no created paths recorded", Reason: "the workspace couldn't be compared"}
	}
	for _, path := range ev.Workspace.Created {
		if !utf8.ValidString(path) || strings.ContainsAny(path, "\r\n\u2028\u2029") {
			return Decision{Outcome: GraderError, Seen: "ambiguous created paths", Reason: "a created path can't be represented as one UTF-8 line"}
		}
	}
	text := strings.Join(ev.Workspace.Created, "\n")
	d := r.decideText(text, ev)
	d.Seen = fmt.Sprintf("files created during the trial (%d)", len(ev.Workspace.Created))
	if text != "" {
		d.Seen += ": " + excerpt(text)
	}
	return d
}

func (r Regex) decideFile(ev Evidence) Decision {
	ws := ev.Workspace
	file := r.Target.File
	if ws == nil {
		return Decision{Outcome: Inconclusive, Seen: "no workspace", Reason: "the workspace couldn't be compared, so the file couldn't be read"}
	}
	text, found, err := ws.read(file)
	switch {
	case err != nil:
		return Decision{Outcome: GraderError, Seen: "the file " + file + " couldn't be read", Reason: err.Error()}
	case !found && r.Match == "contains", !found && r.count > 0:
		return Decision{Outcome: Failed, Seen: "no file " + file, Reason: "the file " + file + " doesn't exist after the trial, so the pattern can't be in it"}
	case !found:
		return Decision{Outcome: Inconclusive, Seen: "no file " + file, Reason: "the file " + file + " doesn't exist after the trial, so its absence of the pattern can't be shown"}
	}
	d := r.decideText(text, ev)
	d.Seen = "the file " + file + ": " + excerpt(text)
	return d
}

func (r Regex) decideText(text string, ev Evidence) Decision {
	covered, reason := true, ""
	suffix := 0
	if r.Target.Trace {
		covered, reason = ev.traceCoverage()
		if !covered {
			suffix = r.traceSuffix
		}
	}
	deadline := time.Now().Add(regexTotalTime - r.preparation)
	re := *r.compiled
	n, err := countMatches(&re, text, r.Match == "contains", suffix, deadline)
	if err != nil {
		return Decision{Outcome: GraderError, Reason: err.Error()}
	}
	if !covered && (text == "" || n <= r.count) {
		return Decision{Outcome: Inconclusive, Reason: fmt.Sprintf("%d confirmed matches cannot decide the check without trace coverage: %s", n, reason)}
	}
	d := Decision{Matches: &n}
	in := " in " + r.subject()
	pass := false
	switch r.Match {
	case "contains":
		pass = n > 0
		d.Reason = "the pattern wasn't found" + in
		if pass {
			d.Reason = "the pattern was found" + in
			d.Matches = nil
		}
	case "not_contains":
		pass = n == 0
		d.Reason = fmt.Sprintf("the pattern was found %d times%s, and it must not appear", n, in)
		if pass {
			d.Reason = "the pattern wasn't found" + in + ", as required"
		}
	default:
		pass = n == r.count
		d.Reason = fmt.Sprintf("the pattern was found %d times%s, and exactly %d were required", n, in, r.count)
	}
	d.Outcome = Failed
	if pass {
		d.Outcome = Passed
	}
	return d
}

func countMatches(re *regexp2.Regexp, text string, firstOnly bool, suffix int, deadline time.Time) (int, error) {
	tooSlow := fmt.Errorf("the pattern took longer than %s in total", regexTotalTime)
	if time.Until(deadline) <= 0 {
		return 0, tooSlow
	}
	units := toUnits(text)
	n := 0
	re.MatchTimeout = time.Until(deadline)
	if re.MatchTimeout <= 0 {
		return 0, tooSlow
	}
	m, err := re.FindRunesMatch(units)
	for ; m != nil && err == nil; m, err = re.FindNextMatch(m) {
		if len(units)-m.RuneIndex-m.RuneLength < suffix {
			break
		}
		n++
		re.MatchTimeout = time.Until(deadline)
		if re.MatchTimeout <= 0 {
			return 0, tooSlow
		}
		if firstOnly {
			return n, nil
		}
	}
	switch {
	case errors.Is(err, regexp2.ErrMatchTimeout):
		return 0, tooSlow
	case errors.Is(err, regexp2.ErrBacktrackingStackLimit):
		return 0, fmt.Errorf("the pattern reached the backtracking limit of %d", regexBacktracking)
	case err != nil:
		return 0, err
	}
	if time.Now().After(deadline) {
		return 0, tooSlow
	}
	return n, nil
}

func toUnits(s string) []rune {
	u := utf16.Encode([]rune(s))
	out := make([]rune, len(u))
	for i, c := range u {
		out[i] = rune(c)
	}
	return out
}

func splitAstral(p string) string {
	var b strings.Builder
	escaped := false
	for _, r := range p {
		if r == '\\' && !escaped {
			escaped = true
			continue
		}
		if r > 0xFFFF {
			hi, lo := utf16.EncodeRune(r)
			fmt.Fprintf(&b, `\u%04X\u%04X`, hi, lo)
		} else {
			if escaped {
				b.WriteByte('\\')
			}
			b.WriteRune(r)
		}
		escaped = false
	}
	if escaped {
		b.WriteByte('\\')
	}
	return b.String()
}

func uniqueRunes(s string) map[rune]bool {
	m := map[rune]bool{}
	for _, r := range s {
		m[r] = true
	}
	return m
}
