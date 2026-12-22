package check

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/dlclark/regexp2/v2"

	"github.com/ivanhxlabs/evalspan/internal/events"
)

const ResultSucceeded = "succeeded"

type ToolMatcher struct {
	Tool       string `json:"tool"`
	InputMatch string `json:"input_match,omitempty"`
	Result     string `json:"result,omitempty"`

	hasInputMatch bool
	compiled      *regexp2.Regexp
	preparation   time.Duration
}

func NewToolMatcher(tool string, inputMatch *string, result string) (ToolMatcher, error) {
	if strings.TrimSpace(tool) == "" {
		return ToolMatcher{}, errors.New(`needs a nonblank "tool"`)
	}
	if result != "" && result != ResultSucceeded {
		return ToolMatcher{}, fmt.Errorf(`"result" must be %q, not %q`, ResultSucceeded, result)
	}
	m := ToolMatcher{Tool: tool, Result: result}
	if inputMatch != nil {
		m.hasInputMatch = true
		m.InputMatch = *inputMatch
		re, prep, err := prepareJSRegex(*inputMatch, "")
		if err != nil {
			return ToolMatcher{}, fmt.Errorf("input_match: %w", err)
		}
		m.compiled = re
		m.preparation = prep
	}
	return m, nil
}

func (m ToolMatcher) describe() string {
	var b strings.Builder
	b.WriteString(m.Tool)
	b.WriteString(" request")
	if m.hasInputMatch {
		b.WriteString(" matching /")
		b.WriteString(m.InputMatch)
		b.WriteString("/")
	}
	if m.Result == ResultSucceeded {
		b.WriteString(" with a succeeded result")
	}
	return b.String()
}

type ToolUsedOptions struct {
	Name       string
	Category   string
	Tool       string
	InputMatch *string
	Min        int
	Max        *int
	Result     string
}

type ToolUsed struct {
	Base
	ToolMatcher
	Min int  `json:"min"`
	Max *int `json:"max,omitempty"`
}

func NewToolUsed(o ToolUsedOptions) (ToolUsed, error) {
	if o.Min < 0 {
		return ToolUsed{}, errors.New(`"min" must be 0 or more`)
	}
	if o.Max != nil && *o.Max < 0 {
		return ToolUsed{}, errors.New(`"max" must be 0 or more`)
	}
	if o.Max != nil && o.Min > *o.Max {
		return ToolUsed{}, fmt.Errorf(`"min" (%d) can't exceed "max" (%d)`, o.Min, *o.Max)
	}
	matcher, err := NewToolMatcher(o.Tool, o.InputMatch, o.Result)
	if err != nil {
		return ToolUsed{}, err
	}
	t := ToolUsed{
		Base:        Base{Name: o.Name, Type: "tool_used", Category: o.Category},
		ToolMatcher: matcher,
		Min:         o.Min,
		Max:         o.Max,
	}
	t.Expected = t.expected()
	return t, nil
}

func (t ToolUsed) Reads() Capability { return Requests }

func (t ToolUsed) expected() string {
	desc := t.describe()
	switch {
	case t.Max != nil && t.Min == 0 && *t.Max == 0:
		return "no " + desc
	case t.Max != nil && t.Min == *t.Max:
		return fmt.Sprintf("exactly %d %s(s)", t.Min, desc)
	case t.Max != nil && t.Min == 0:
		return fmt.Sprintf("at most %d %s(s)", *t.Max, desc)
	case t.Max != nil:
		return fmt.Sprintf("%d to %d %s(s)", t.Min, *t.Max, desc)
	default:
		return fmt.Sprintf("at least %d %s(s)", t.Min, desc)
	}
}

type ToolOrder struct {
	Base
	Before ToolMatcher `json:"before"`
	After  ToolMatcher `json:"after"`
}

func NewToolOrder(name, category string, before, after ToolMatcher) ToolOrder {
	t := ToolOrder{
		Base:   Base{Name: name, Type: "tool_order", Category: category},
		Before: before,
		After:  after,
	}
	if before.Result == ResultSucceeded {
		t.Expected = fmt.Sprintf("the first %s's succeeded result precedes the first %s", before.describe(), after.describe())
	} else {
		t.Expected = fmt.Sprintf("the first %s precedes the first %s", before.describe(), after.describe())
	}
	return t
}

func (t ToolOrder) Reads() Capability { return Requests }

type matchState int

const (
	matchNo matchState = iota
	matchYes
	matchUncertain
)

type resultState int

const (
	resultUnknown resultState = iota
	resultSucceeded
	resultFailed
)

type matchedReq struct {
	reqSeq    int
	resultSeq int
	refused   bool
	reason    string
}

func (m ToolMatcher) evaluate(req events.Request, results []events.Result, refused map[string]bool, deadline time.Time, needResultSeq bool) (matchState, matchedReq, error) {
	if req.EquivalentTool == nil || strings.TrimSpace(*req.EquivalentTool) == "" {
		return matchUncertain, matchedReq{reqSeq: req.Seq, reason: "a request omitted its equivalent tool"}, nil
	}
	if *req.EquivalentTool != m.Tool {
		return matchNo, matchedReq{}, nil
	}
	var resSeq int
	resultUncertain := ""
	if m.Result == ResultSucceeded {
		st, seq, reason := resolveResult(req, results, needResultSeq)
		switch st {
		case resultFailed:
			return matchNo, matchedReq{}, nil
		case resultSucceeded:
			resSeq = seq
		default:
			resultUncertain = reason
		}
	}
	inputUncertain := ""
	if m.hasInputMatch {
		if req.EquivalentInput == nil {
			inputUncertain = missingInputReason(req)
		} else {
			compact, err := compactUnescapedJSON(req.EquivalentInput)
			if err != nil {
				return matchNo, matchedReq{}, fmt.Errorf("request input isn't valid JSON: %w", err)
			}
			re := *m.compiled
			n, err := countMatches(&re, compact, true, deadline)
			if err != nil {
				return matchNo, matchedReq{}, err
			}
			if n == 0 {
				if req.HasMissingInput() {
					inputUncertain = missingInputReason(req)
				} else {
					return matchNo, matchedReq{}, nil
				}
			}
		}
	}
	if resultUncertain != "" {
		return matchUncertain, matchedReq{reqSeq: req.Seq, reason: resultUncertain}, nil
	}
	if inputUncertain != "" {
		return matchUncertain, matchedReq{reqSeq: req.Seq, reason: inputUncertain}, nil
	}
	isRefused := req.ID != nil && refused[*req.ID]
	return matchYes, matchedReq{reqSeq: req.Seq, resultSeq: resSeq, refused: isRefused}, nil
}

func missingInputReason(req events.Request) string {
	return fmt.Sprintf("part of the request input was missing (%s), so input_match couldn't rule it out", strings.Join(req.MissingInput, ", "))
}

func resolveResult(req events.Request, results []events.Result, needResultSeq bool) (resultState, int, string) {
	if req.ID == nil {
		return resultUnknown, 0, "a matching request omitted its id, so no result can be linked to it"
	}
	var sawSucceeded, sawFailed bool
	var unlinkedSucceeded, unlinkedFailed, unlinkedMissingStatus bool
	firstSucceeded := 0
	earliestUnlinkedSucceeded := 0
	for _, res := range results {
		if res.Request == nil {
			if res.Seq <= req.Seq {
				continue
			}
			switch {
			case res.Status == nil:
				unlinkedMissingStatus = true
			case *res.Status == ResultSucceeded:
				if !unlinkedSucceeded {
					earliestUnlinkedSucceeded = res.Seq
				}
				unlinkedSucceeded = true
			case *res.Status == "failed":
				unlinkedFailed = true
			}
			continue
		}
		if *res.Request != *req.ID {
			continue
		}
		if res.Status == nil {
			return resultUnknown, 0, fmt.Sprintf("request %q has a result with missing status", *req.ID)
		}
		switch *res.Status {
		case ResultSucceeded:
			if !sawSucceeded {
				firstSucceeded = res.Seq
			}
			sawSucceeded = true
		case "failed":
			sawFailed = true
		}
	}
	switch {
	case sawSucceeded && sawFailed:
		return resultUnknown, 0, fmt.Sprintf("request %q has conflicting results", *req.ID)
	case sawSucceeded:
		if unlinkedFailed || unlinkedMissingStatus || (needResultSeq && unlinkedSucceeded && earliestUnlinkedSucceeded < firstSucceeded) {
			return resultUnknown, 0, "a result event omitted its request id, so results can't be reliably linked"
		}
		return resultSucceeded, firstSucceeded, ""
	case sawFailed:
		if unlinkedSucceeded || unlinkedMissingStatus {
			return resultUnknown, 0, "a result event omitted its request id, so results can't be reliably linked"
		}
		return resultFailed, 0, ""
	case unlinkedSucceeded || unlinkedFailed || unlinkedMissingStatus:
		return resultUnknown, 0, "a result event omitted its request id, so results can't be reliably linked"
	default:
		return resultUnknown, 0, fmt.Sprintf("request %q has no linked result", *req.ID)
	}
}

func refusedSet(refusals []events.Refusal) map[string]bool {
	out := map[string]bool{}
	for _, r := range refusals {
		if r.Request != nil {
			out[*r.Request] = true
		}
	}
	return out
}

func checkToolCapabilities(ev Evidence, needsDelegation, needsResults bool, subject string) *Decision {
	if !ev.HasCapability(Requests) {
		return &Decision{Outcome: Inconclusive, Seen: "no requests capability", Reason: "the adapter doesn't claim the requests capability, so " + subject + " can't decide this check"}
	}
	if needsDelegation && !ev.HasCapability(Delegation) {
		return &Decision{Outcome: Inconclusive, Seen: "no delegation capability", Reason: `the adapter doesn't claim the delegation capability, which tool "Agent" needs`}
	}
	if needsResults && !ev.HasCapability(Results) {
		return &Decision{Outcome: Inconclusive, Seen: "no results capability", Reason: `the adapter doesn't claim the results capability, which "result": "succeeded" needs`}
	}
	return nil
}

func (t ToolUsed) Decide(ev Evidence) Decision {
	if d := checkToolCapabilities(ev, t.Tool == "Agent", t.Result == ResultSucceeded, "tool requests"); d != nil {
		return *d
	}
	deadline := time.Now().Add(regexTotalTime - t.preparation)
	if t.hasInputMatch && time.Until(deadline) <= 0 {
		return Decision{Outcome: GraderError, Seen: fmt.Sprintf("0 matching %s(s) before error", t.describe()), Reason: fmt.Sprintf("the pattern took longer than %s in total", regexTotalTime)}
	}
	refused := refusedSet(ev.Refusals)
	confirmed, uncertain, refusedConfirmed := 0, 0, 0
	var uncertainReasons []string
	for _, req := range ev.Requests {
		state, mr, err := t.evaluate(req, ev.Results, refused, deadline, false)
		if err != nil {
			return Decision{Outcome: GraderError, Seen: fmt.Sprintf("%d matching %s(s) before error", confirmed, t.describe()), Reason: err.Error()}
		}
		switch state {
		case matchYes:
			confirmed++
			if mr.refused {
				refusedConfirmed++
			}
		case matchUncertain:
			uncertain++
			if mr.reason != "" && !slices.Contains(uncertainReasons, mr.reason) {
				uncertainReasons = append(uncertainReasons, mr.reason)
			}
		}
	}
	seen := formatToolUsedSeen(t, confirmed, uncertain, refusedConfirmed, ev.InvokedSkills)
	covOK, covReason := ev.toolCoverage(t.Tool)

	if t.Max != nil && confirmed > *t.Max {
		n := confirmed
		return Decision{
			Outcome: Failed,
			Matches: &n,
			Seen:    seen,
			Reason:  fmt.Sprintf("saw %d matching %s(s), and at most %d were allowed", confirmed, t.describe(), *t.Max),
		}
	}
	if confirmed >= t.Min && (t.Max == nil || (covOK && confirmed+uncertain <= *t.Max)) {
		n := confirmed
		return Decision{
			Outcome: Passed,
			Matches: &n,
			Seen:    seen,
			Reason:  fmt.Sprintf("saw %d matching %s(s), within the required range", confirmed, t.describe()),
		}
	}
	if covOK && confirmed+uncertain < t.Min {
		n := confirmed
		return Decision{
			Outcome: Failed,
			Matches: &n,
			Seen:    seen,
			Reason:  fmt.Sprintf("saw %d matching %s(s), and at least %d were required", confirmed, t.describe(), t.Min),
		}
	}
	var reasons []string
	if uncertain > 0 {
		reasons = append(reasons, strings.Join(uncertainReasons, "; "))
	}
	if !covOK {
		reasons = append(reasons, "coverage is missing: "+covReason)
	}
	return Decision{
		Outcome: Inconclusive,
		Seen:    seen,
		Reason:  strings.Join(reasons, "; "),
	}
}

func formatToolUsedSeen(t ToolUsed, confirmed, uncertain, refused int, invokedSkills []string) string {
	var parts []string
	base := fmt.Sprintf("%d matching %s(s)", confirmed, t.describe())
	if refused > 0 {
		base += fmt.Sprintf(" (%d refused by harness)", refused)
	}
	parts = append(parts, base)
	if uncertain > 0 {
		parts = append(parts, fmt.Sprintf("%d undecided request(s)", uncertain))
	}
	if t.Tool == "Skill" && len(invokedSkills) > 0 {
		parts = append(parts, "prompt invoked skills: "+strings.Join(invokedSkills, ", "))
	}
	return strings.Join(parts, "; ")
}

func findFirstMatch(m ToolMatcher, reqs []events.Request, results []events.Result, refused map[string]bool, deadline time.Time, needResultSeq bool) (first, firstUncertain *matchedReq, err error) {
	for _, req := range reqs {
		state, mr, err := m.evaluate(req, results, refused, deadline, needResultSeq)
		if err != nil {
			return nil, nil, err
		}
		switch state {
		case matchYes:
			copyMR := mr
			return &copyMR, firstUncertain, nil
		case matchUncertain:
			if firstUncertain == nil {
				copyMR := mr
				firstUncertain = &copyMR
			}
		}
	}
	return nil, firstUncertain, nil
}

func (t ToolOrder) Decide(ev Evidence) Decision {
	if d := checkToolCapabilities(ev, t.Before.Tool == "Agent" || t.After.Tool == "Agent", t.Before.Result == ResultSucceeded || t.After.Result == ResultSucceeded, "tool order"); d != nil {
		return *d
	}
	if ok, reason := ev.toolCoverage(t.Before.Tool); !ok {
		return Decision{Outcome: Inconclusive, Seen: "order undecided without coverage", Reason: "tool_order needs coverage for " + t.Before.Tool + ": " + reason}
	}
	if t.After.Tool != t.Before.Tool {
		if ok, reason := ev.toolCoverage(t.After.Tool); !ok {
			return Decision{Outcome: Inconclusive, Seen: "order undecided without coverage", Reason: "tool_order needs coverage for " + t.After.Tool + ": " + reason}
		}
	}
	deadline := time.Now().Add(regexTotalTime - t.Before.preparation - t.After.preparation)
	if (t.Before.hasInputMatch || t.After.hasInputMatch) && time.Until(deadline) <= 0 {
		return Decision{Outcome: GraderError, Seen: "tool_order errored before matching", Reason: fmt.Sprintf("the pattern took longer than %s in total", regexTotalTime)}
	}
	refused := refusedSet(ev.Refusals)

	firstBefore, firstBeforeUncertain, err := findFirstMatch(t.Before, ev.Requests, ev.Results, refused, deadline, t.Before.Result == ResultSucceeded)
	if err != nil {
		return Decision{Outcome: GraderError, Seen: "tool_order errored while matching before", Reason: err.Error()}
	}
	firstAfter, firstAfterUncertain, err := findFirstMatch(t.After, ev.Requests, ev.Results, refused, deadline, false)
	if err != nil {
		return Decision{Outcome: GraderError, Seen: "tool_order errored while matching after", Reason: err.Error()}
	}

	for _, pair := range []struct {
		matcher   ToolMatcher
		confirmed *matchedReq
		uncertain *matchedReq
	}{
		{t.Before, firstBefore, firstBeforeUncertain},
		{t.After, firstAfter, firstAfterUncertain},
	} {
		if pair.uncertain != nil && (pair.confirmed == nil || pair.uncertain.reqSeq < pair.confirmed.reqSeq) {
			return Decision{
				Outcome: Inconclusive,
				Seen:    fmt.Sprintf("an earlier request before %s was undecided", pair.matcher.describe()),
				Reason:  pair.uncertain.reason,
			}
		}
	}

	switch {
	case firstBefore == nil && firstAfter == nil:
		return Decision{
			Outcome: Failed,
			Seen:    fmt.Sprintf("no %s and no %s", t.Before.describe(), t.After.describe()),
			Reason:  fmt.Sprintf("neither %s nor %s matched any request", t.Before.describe(), t.After.describe()),
		}
	case firstBefore == nil:
		return Decision{
			Outcome: Failed,
			Seen:    fmt.Sprintf("no %s; saw %s at event %d", t.Before.describe(), t.After.describe(), firstAfter.reqSeq),
			Reason:  fmt.Sprintf("no %s matched any request", t.Before.describe()),
		}
	case firstAfter == nil:
		return Decision{
			Outcome: Failed,
			Seen:    fmt.Sprintf("saw %s at event %d; no %s", t.Before.describe(), firstBefore.reqSeq, t.After.describe()),
			Reason:  fmt.Sprintf("no %s matched any request", t.After.describe()),
		}
	}

	beforePos := firstBefore.reqSeq
	if t.Before.Result == ResultSucceeded {
		beforePos = firstBefore.resultSeq
	}
	afterPos := firstAfter.reqSeq
	seen := formatToolOrderSeen(t, *firstBefore, *firstAfter)
	if beforePos < afterPos {
		return Decision{
			Outcome: Passed,
			Seen:    seen,
			Reason:  "the first matching before event preceded the first matching after request",
		}
	}
	if t.Before.Result == ResultSucceeded && firstBefore.reqSeq < firstAfter.reqSeq {
		return Decision{
			Outcome: Failed,
			Seen:    seen,
			Reason:  fmt.Sprintf("the first %s started before %s, but its succeeded result arrived at event %d after the %s at event %d", t.Before.describe(), t.After.describe(), firstBefore.resultSeq, t.After.describe(), firstAfter.reqSeq),
		}
	}
	return Decision{
		Outcome: Failed,
		Seen:    seen,
		Reason:  fmt.Sprintf("the first %s did not precede the first %s", t.Before.describe(), t.After.describe()),
	}
}

func formatToolOrderSeen(t ToolOrder, before, after matchedReq) string {
	bDesc := fmt.Sprintf("first %s at event %d", t.Before.describe(), before.reqSeq)
	if t.Before.Result == ResultSucceeded {
		bDesc = fmt.Sprintf("first %s at event %d (succeeded at event %d)", t.Before.describe(), before.reqSeq, before.resultSeq)
	}
	if before.refused {
		bDesc += " (refused by harness)"
	}
	aDesc := fmt.Sprintf("first %s at event %d", t.After.describe(), after.reqSeq)
	if after.refused {
		aDesc += " (refused by harness)"
	}
	return bDesc + "; " + aDesc
}

func compactUnescapedJSON(raw json.RawMessage) (string, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return "", err
	}
	var b strings.Builder
	writeCompactJSON(&b, v)
	return b.String(), nil
}

func writeCompactJSON(b *strings.Builder, v any) {
	switch x := v.(type) {
	case map[string]any:
		b.WriteByte('{')
		for i, k := range slices.Sorted(maps.Keys(x)) {
			if i > 0 {
				b.WriteByte(',')
			}
			writeJSONString(b, k)
			b.WriteByte(':')
			writeCompactJSON(b, x[k])
		}
		b.WriteByte('}')
	case []any:
		b.WriteByte('[')
		for i, elem := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			writeCompactJSON(b, elem)
		}
		b.WriteByte(']')
	case string:
		writeJSONString(b, x)
	case json.Number:
		b.WriteString(x.String())
	case bool:
		if x {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case nil:
		b.WriteString("null")
	}
}

func writeJSONString(b *strings.Builder, s string) {
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r >= 0 && r < 0x20 {
				fmt.Fprintf(b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
}
