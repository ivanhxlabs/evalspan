package check

import (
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
	Name     string `json:"name"`
	Type     string `json:"type"`
	Category string `json:"category"`
	Target   string `json:"target"`
	Pattern  string `json:"pattern"`
	Flags    string `json:"flags,omitempty"`
	Match    string `json:"match"`

	count       int
	compiled    *regexp2.Regexp
	preparation time.Duration
}

func NewRegex(name, category, pattern, flags, match string) (Regex, error) {
	r := Regex{Name: name, Type: "regex", Category: category, Target: "last_message", Pattern: pattern, Flags: flags, Match: match}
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
	start := time.Now()
	re, err := r.compile()
	if err != nil {
		return Regex{}, err
	}
	r.compiled = re
	r.preparation = time.Since(start)
	return r, nil
}

func (r Regex) Expected() string {
	pattern := "/" + r.Pattern + "/" + r.Flags
	switch r.Match {
	case "not_contains":
		return "the final answer doesn't match " + pattern
	case "contains":
		return "the final answer matches " + pattern
	default:
		return fmt.Sprintf("the final answer matches %s exactly %d times", pattern, r.count)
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

type Outcome string

const (
	Passed       Outcome = "passed"
	Failed       Outcome = "failed"
	Inconclusive Outcome = "inconclusive"
	GraderError  Outcome = "grader error"
)

type Decision struct {
	Outcome Outcome `json:"outcome"`
	Matches *int    `json:"matches,omitempty"`
	Reason  string  `json:"reason"`
}

func (r Regex) Decide(answer *string) Decision {
	if answer == nil {
		return Decision{Outcome: Inconclusive, Reason: "no final answer was reported, so the pattern couldn't be looked for"}
	}
	deadline := time.Now().Add(regexTotalTime - r.preparation)
	re := *r.compiled
	n, err := countMatches(&re, *answer, r.Match == "contains", deadline)
	if err != nil {
		return Decision{Outcome: GraderError, Reason: err.Error()}
	}
	d := Decision{Matches: &n}
	pass := false
	switch r.Match {
	case "contains":
		pass = n > 0
		d.Reason = "the pattern wasn't found in the final answer"
		if pass {
			d.Reason = "the pattern was found in the final answer"
			d.Matches = nil
		}
	case "not_contains":
		pass = n == 0
		d.Reason = fmt.Sprintf("the pattern was found %d times in the final answer, and it must not appear", n)
		if pass {
			d.Reason = "the pattern wasn't found in the final answer, as required"
		}
	default:
		pass = n == r.count
		d.Reason = fmt.Sprintf("the pattern was found %d times in the final answer, and exactly %d were required", n, r.count)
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
