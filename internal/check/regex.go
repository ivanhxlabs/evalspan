package check

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/dlclark/regexp2/v2"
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
	compiled    *regexp2.Regexp
	preparation time.Duration
}

type Target struct {
	File string
}

func (t Target) MarshalJSON() ([]byte, error) {
	if t.File == "" {
		return json.Marshal("last_message")
	}
	return json.Marshal(map[string]string{"source": "file", "path": t.File})
}

type RegexOptions struct {
	Name, Category string
	Pattern        string
	Flags          string
	Match          string
	Target         Target
}

func NewRegex(o RegexOptions) (Regex, error) {
	r := Regex{Base: Base{Name: o.Name, Type: "regex", Category: o.Category}, Target: o.Target, Pattern: o.Pattern, Flags: o.Flags, Match: o.Match}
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
	re, err := r.compile()
	if err != nil {
		return Regex{}, err
	}
	r.compiled = re
	r.preparation = time.Since(start)
	return r, nil
}

func (r Regex) subject() string {
	if r.Target.File != "" {
		return "the file " + r.Target.File
	}
	return "the final answer"
}

func (r Regex) Reads() Capability {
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

func (r Regex) compile() (*regexp2.Regexp, error) {
	opts := regexp2.ECMAScript
	for _, f := range r.Flags {
		switch f {
		case 'i':
			opts |= regexp2.IgnoreCase
		case 'm':
			opts |= regexp2.Multiline
		case 's':
			opts |= regexp2.Singleline
		case 'g':
		default:
			return nil, fmt.Errorf("flag %q isn't supported; use i, m, s or g", f)
		}
	}
	if strings.Count(r.Flags, "")-1 != len(uniqueRunes(r.Flags)) {
		return nil, fmt.Errorf("flags %q repeat a flag", r.Flags)
	}
	re, err := regexp2.Compile(splitAstral(r.Pattern), opts, regexp2.OptionMaxBacktrackingStackSize(regexBacktracking))
	if err != nil {
		return nil, errors.New("pattern isn't a valid JavaScript regular expression")
	}
	return re, nil
}

func (r Regex) Decide(ev Evidence) Decision {
	if r.Target.File != "" {
		return r.decideFile(ev.Workspace)
	}
	if ev.Answer == nil {
		return Decision{Outcome: Inconclusive, Seen: "no final answer", Reason: "no final answer was reported, so the pattern couldn't be looked for"}
	}
	d := r.decideText(*ev.Answer)
	d.Seen = "the final answer: " + excerpt(*ev.Answer)
	return d
}

func (r Regex) decideFile(ws *Workspace) Decision {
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
	d := r.decideText(text)
	d.Seen = "the file " + file + ": " + excerpt(text)
	return d
}

func (r Regex) decideText(text string) Decision {
	deadline := time.Now().Add(regexTotalTime - r.preparation)
	re := *r.compiled
	n, err := countMatches(&re, text, r.Match == "contains", deadline)
	if err != nil {
		return Decision{Outcome: GraderError, Reason: err.Error()}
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

func countMatches(re *regexp2.Regexp, text string, firstOnly bool, deadline time.Time) (int, error) {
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
