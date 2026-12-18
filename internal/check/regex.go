// Package check decides checks from an attempt's evidence.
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

// Limits on one regex check, however many searches it makes.
const (
	regexTotalTime    = 10 * time.Second
	regexBacktracking = 10_000_000
)

// Regex is a `regex` check on the caller's final answer.
type Regex struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Category string `json:"category"`
	Target   string `json:"target"`
	Pattern  string `json:"pattern"`
	Flags    string `json:"flags,omitempty"`
	Match    string `json:"match"`

	count       int // for count:N
	compiled    *regexp2.Regexp
	preparation time.Duration
}

// NewRegex checks a regex check's options and compiles its pattern once, so
// a bad pattern is an error before launch.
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

// Count is N in count:N.
func (r Regex) Count() int { return r.count }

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
			// Every match is searched for anyway.
		default:
			return nil, fmt.Errorf("flag %q isn't supported; use i, m, s or g", f)
		}
	}
	if strings.Count(r.Flags, "")-1 != len(uniqueRunes(r.Flags)) {
		return nil, fmt.Errorf("flags %q repeat a flag", r.Flags)
	}
	re, err := regexp2.Compile(splitAstral(r.Pattern), opts, regexp2.OptionMaxBacktrackingStackSize(regexBacktracking))
	if err != nil {
		// The compiler's message quotes the pattern, which a message must
		// never do: it may hold the answer.
		return nil, errors.New("pattern isn't a valid JavaScript regular expression")
	}
	return re, nil
}

// Outcome is a check's finding.
type Outcome string

// Outcomes.
const (
	Passed       Outcome = "passed"
	Failed       Outcome = "failed"
	Inconclusive Outcome = "inconclusive"
	GraderError  Outcome = "grader error"
)

// Decision is a finding with the facts behind it.
type Decision struct {
	Outcome Outcome `json:"outcome"`
	Matches *int    `json:"matches,omitempty"`
	Reason  string  `json:"reason"`
}

// Decide runs the check on the caller's final answer. answer is nil when no
// final answer was seen.
func (r Regex) Decide(answer *string) Decision {
	if answer == nil {
		return Decision{Outcome: Inconclusive, Reason: "no final answer was reported, so the pattern couldn't be looked for"}
	}
	// Charge the one-time preparation, not time spent awaiting confirmation
	// or running the adapter. Keep the mutable timeout local to this grade.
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
			d.Matches = nil // the search stopped at the first match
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

// countMatches counts matches as JavaScript's global search does, over
// UTF-16 code units, within the check's total time.
func countMatches(re *regexp2.Regexp, text string, firstOnly bool, deadline time.Time) (int, error) {
	tooSlow := fmt.Errorf("the pattern took longer than %s in total", regexTotalTime)
	if time.Until(deadline) <= 0 {
		return 0, tooSlow
	}
	units := toUnits(text)
	n := 0
	// Each search gets only what is left of the total, and the total is
	// checked after every search, a successful one included.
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

// toUnits turns text into UTF-16 code units, one per rune, which is how
// JavaScript without the u flag sees a string.
func toUnits(s string) []rune {
	u := utf16.Encode([]rune(s))
	out := make([]rune, len(u))
	for i, c := range u {
		out[i] = rune(c)
	}
	return out
}

// splitAstral writes a character above U+FFFF in a pattern as its two \u
// escapes, as JavaScript reads it without the u flag. A backslash before it
// escapes only its first code unit, which stays that unit, so the backslash
// is dropped rather than left to escape the first \u.
func splitAstral(p string) string {
	var b strings.Builder
	escaped := false // the previous rune is a backslash that escapes this one
	for _, r := range p {
		if r == '\\' && !escaped {
			escaped = true // delay writing until we know what it escapes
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
