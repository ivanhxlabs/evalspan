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

	"github.com/dlclark/regexp2/v2"
	"github.com/dlclark/regexp2/v2/syntax"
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
	Trace bool
	File  string
}

func (t Target) MarshalJSON() ([]byte, error) {
	if t.Trace {
		return json.Marshal("trace")
	}
	if t.File == "" {
		return json.Marshal("last_message")
	}
	return json.Marshal(map[string]string{"source": "file", "path": t.File})
}

type RegexOptions struct {
	Name, Category string
	Weight         float64
	Arm            string
	Pattern        string
	Flags          string
	Match          string
	Target         Target
}

func NewRegex(o RegexOptions) (Regex, error) {
	r := Regex{Base: Base{Name: o.Name, Type: "regex", Category: o.Category, Weight: o.Weight, Arm: o.Arm}, Target: o.Target, Pattern: o.Pattern, Flags: o.Flags, Match: o.Match}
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
	if r.Target.File != "" {
		return "the file " + r.Target.File
	}
	return "the final answer"
}

func (r Regex) Reads() Capability {
	if r.Target.Trace {
		return Trace
	}
	if r.Target.File != "" {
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
	if r.Target.File != "" {
		return r.decideFile(ev)
	}
	if !ev.HasCapability(Answer) {
		return Decision{Outcome: Inconclusive, Seen: "no answer capability", Reason: "the adapter doesn't claim the answer capability, so the final answer can't decide this check"}
	}
	if ev.Answer == nil {
		return Decision{Outcome: Inconclusive, Seen: "no final answer", Reason: "no final answer was reported, so the pattern couldn't be looked for"}
	}
	d := r.decideText(*ev.Answer, ev)
	d.Seen = "the final answer: " + excerpt(*ev.Answer)
	return d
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
