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
	Tool       string  `json:"tool"`
	InputMatch *string `json:"input_match,omitempty" nullable:"no"`
	Result     string  `json:"result,omitempty"`

	compiled    *regexp2.Regexp
	preparation time.Duration
}

func NewToolMatcher(tool string, inputMatch, result *string) (ToolMatcher, error) {
	if strings.TrimSpace(tool) == "" {
		return ToolMatcher{}, errors.New(`needs a nonblank "tool"`)
	}
	m := ToolMatcher{Tool: tool}
	if result != nil {
		if *result != ResultSucceeded {
			return ToolMatcher{}, fmt.Errorf(`"result" must be %q, not %q`, ResultSucceeded, *result)
		}
		m.Result = *result
	}
	if inputMatch != nil {
		m.InputMatch = inputMatch
		start := time.Now()
		re, err := compileJSRegex(*inputMatch, regexp2.ECMAScript)
		if err != nil {
			return ToolMatcher{}, fmt.Errorf("input_match: %w", err)
		}
		m.compiled = re
		m.preparation = time.Since(start)
	}
	return m, nil
}

type SkillMatchBudget struct {
	deadline time.Time
}

func NewSkillMatchBudget() SkillMatchBudget {
	return SkillMatchBudget{deadline: time.Now().Add(regexTotalTime)}
}

func (b SkillMatchBudget) Match(pattern string, removed, remaining []string) (bool, bool, error) {
	re, err := compileJSRegex(pattern, regexp2.ECMAScript)
	if err != nil {
		return false, false, err
	}
	matches := func(names []string) (bool, error) {
		for _, name := range names {
			var input strings.Builder
			writeCompactJSON(&input, map[string]any{"skill": name})
			n, err := countMatches(re, input.String(), true, 0, b.deadline)
			if err != nil {
				return false, err
			}
			if n > 0 {
				return true, nil
			}
		}
		return false, nil
	}
	hitRemoved, err := matches(removed)
	if err != nil {
		return false, false, err
	}
	hitRemaining, err := matches(remaining)
	return hitRemoved, hitRemaining, err
}

func (m ToolMatcher) describe() string {
	var b strings.Builder
	b.WriteString(m.Tool)
	b.WriteString(" request")
	if m.InputMatch != nil {
		b.WriteString(" matching /")
		b.WriteString(*m.InputMatch)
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
	Actor      string
	Weight     float64
	Arm        string
	Tool       string
	InputMatch *string
	Min        int
	Max        *int
	Result     *string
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
		Base:        Base{Name: o.Name, Type: "tool_used", Category: o.Category, Actor: o.Actor, Weight: o.Weight, Arm: o.Arm},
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
	by := ""
	if t.Actor != "" {
		by = " by " + t.Actor
	}
	switch {
	case t.Max != nil && t.Min == 0 && *t.Max == 0:
		return "no " + desc + by
	case t.Max != nil && t.Min == *t.Max:
		return fmt.Sprintf("exactly %d %s(s)%s", t.Min, desc, by)
	case t.Max != nil && t.Min == 0:
		return fmt.Sprintf("at most %d %s(s)%s", *t.Max, desc, by)
	case t.Max != nil:
		return fmt.Sprintf("%d to %d %s(s)%s", t.Min, *t.Max, desc, by)
	default:
		return fmt.Sprintf("at least %d %s(s)%s", t.Min, desc, by)
	}
}

type ToolOrder struct {
	Base
	Before ToolMatcher `json:"before"`
	After  ToolMatcher `json:"after"`
}

func NewToolOrder(name, category, actor string, weight float64, arm string, before, after ToolMatcher) ToolOrder {
	t := ToolOrder{
		Base:   Base{Name: name, Type: "tool_order", Category: category, Actor: actor, Weight: weight, Arm: arm},
		Before: before,
		After:  after,
	}
	by := ""
	if actor != "" {
		by = " by " + actor
	}
	if before.Result == ResultSucceeded {
		t.Expected = fmt.Sprintf("the first %s%s's succeeded result precedes the first %s%s", before.describe(), by, after.describe(), by)
	} else {
		t.Expected = fmt.Sprintf("the first %s%s precedes the first %s%s", before.describe(), by, after.describe(), by)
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
	reqID     string
	agentID   string
	actor     string
	tool      string
	reason    string
}

func optionalString(s string) *string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return &s
}

func (mr matchedReq) toPublic() MatchedRequest {
	return MatchedRequest{
		Request: optionalString(mr.reqID),
		Agent:   optionalString(mr.agentID),
		Actor:   optionalString(mr.actor),
		Tool:    mr.tool,
		Refused: mr.refused,
	}
}

func (m ToolMatcher) evaluate(req events.Request, actor string, ev Evidence, deadline time.Time, needResultSeq bool) (matchState, matchedReq, error) {
	agents, results := ev.Agents, ev.Results
	actorState, actorReason := agents.Match(req.Agent, req.Seq, actor)
	if actorState == actorNo {
		return matchNo, matchedReq{}, nil
	}
	if req.EquivalentTool == nil || strings.TrimSpace(*req.EquivalentTool) == "" {
		return matchUncertain, matchedReq{reqSeq: req.Seq, reason: "a request omitted its equivalent tool"}, nil
	}
	alias := *req.EquivalentTool == "Agent" && ev.delegationTool(m.Tool)
	if *req.EquivalentTool != m.Tool && !alias {
		return matchNo, matchedReq{}, nil
	}
	var resSeq int
	resultUncertain := ""
	if m.Result == ResultSucceeded {
		st, seq, reason := results.resolve(req, needResultSeq)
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
	if m.InputMatch != nil {
		if req.EquivalentInput == nil {
			inputUncertain = missingInputReason(req)
		} else {
			compact, err := compactUnescapedJSON(req.EquivalentInput)
			if err != nil {
				return matchNo, matchedReq{}, fmt.Errorf("request input isn't valid JSON: %w", err)
			}
			re := *m.compiled
			n, err := countMatches(&re, compact, true, 0, deadline)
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
	if actorState == actorUncertain {
		return matchUncertain, matchedReq{reqSeq: req.Seq, reason: actorReason}, nil
	}
	if resultUncertain != "" {
		return matchUncertain, matchedReq{reqSeq: req.Seq, reason: resultUncertain}, nil
	}
	if inputUncertain != "" {
		return matchUncertain, matchedReq{reqSeq: req.Seq, reason: inputUncertain}, nil
	}
	isRefused := req.ID != nil && results.linked[*req.ID].refused
	reqID := ""
	if req.ID != nil {
		reqID = *req.ID
	}
	agentID := ""
	if req.Agent != nil {
		agentID = *req.Agent
	}
	return matchYes, matchedReq{
		reqSeq:    req.Seq,
		resultSeq: resSeq,
		refused:   isRefused,
		reqID:     reqID,
		agentID:   agentID,
		actor:     agents.ActorFor(req.Agent, req.Seq),
		tool:      *req.EquivalentTool,
	}, nil
}

func missingInputReason(req events.Request) string {
	return fmt.Sprintf("part of the request input was missing (%s), so input_match couldn't rule it out", strings.Join(req.MissingInput, ", "))
}

type linkedResult struct {
	firstSuccess, priorUnlinkedSuccess int
	failed, missingStatus, refused     bool
}

type ResultIndex struct {
	linked                                                        map[string]linkedResult
	lastUnlinkedSuccess, lastUnlinkedFailure, lastUnlinkedUnknown int
}

func IndexResults(results []events.Result, refusals []events.Refusal) ResultIndex {
	idx := ResultIndex{linked: make(map[string]linkedResult)}
	for _, res := range results {
		if res.Request == nil {
			switch {
			case res.Status == nil:
				idx.lastUnlinkedUnknown = res.Seq
			case *res.Status == ResultSucceeded:
				idx.lastUnlinkedSuccess = res.Seq
			default:
				idx.lastUnlinkedFailure = res.Seq
			}
			continue
		}
		link := idx.linked[*res.Request]
		switch {
		case res.Status == nil:
			link.missingStatus = true
		case *res.Status == ResultSucceeded:
			if link.firstSuccess == 0 {
				link.firstSuccess = res.Seq
				link.priorUnlinkedSuccess = idx.lastUnlinkedSuccess
			}
		default:
			link.failed = true
		}
		idx.linked[*res.Request] = link
	}
	for _, ref := range refusals {
		if ref.Request != nil {
			link := idx.linked[*ref.Request]
			link.refused = true
			idx.linked[*ref.Request] = link
		}
	}
	return idx
}

func (idx ResultIndex) resolve(req events.Request, needResultSeq bool) (resultState, int, string) {
	if req.ID == nil {
		return resultUnknown, 0, "a matching request omitted its id, so no result can be linked to it"
	}
	link := idx.linked[*req.ID]
	const ambiguous = "a result event omitted its request id, so results can't be reliably linked"
	switch {
	case link.firstSuccess != 0 && link.refused:
		return resultUnknown, 0, fmt.Sprintf("request %q has a refusal that conflicts with its succeeded result", *req.ID)
	case link.missingStatus:
		return resultUnknown, 0, fmt.Sprintf("request %q has a result with missing status", *req.ID)
	case link.firstSuccess != 0 && link.failed:
		return resultUnknown, 0, fmt.Sprintf("request %q has conflicting results", *req.ID)
	case idx.lastUnlinkedUnknown > req.Seq:
		return resultUnknown, 0, ambiguous
	case link.firstSuccess != 0:
		if idx.lastUnlinkedFailure > req.Seq || (needResultSeq && link.priorUnlinkedSuccess > req.Seq) {
			return resultUnknown, 0, ambiguous
		}
		return resultSucceeded, link.firstSuccess, ""
	case idx.lastUnlinkedSuccess > req.Seq:
		return resultUnknown, 0, ambiguous
	case link.failed:
		return resultFailed, 0, ""
	case idx.lastUnlinkedFailure > req.Seq:
		return resultUnknown, 0, ambiguous
	default:
		return resultUnknown, 0, fmt.Sprintf("request %q has no linked result", *req.ID)
	}
}

func checkToolCapabilities(ev Evidence, needsDelegation, needsResults, needsAgents bool, subject string) *Decision {
	if !ev.HasCapability(Requests) {
		return &Decision{Outcome: Inconclusive, Seen: "no requests capability", Reason: "the adapter doesn't claim the requests capability, so " + subject + " can't decide this check"}
	}
	if needsDelegation && !ev.HasCapability(Delegation) {
		return &Decision{Outcome: Inconclusive, Seen: "no delegation capability", Reason: `the adapter doesn't claim the delegation capability, which tool "Agent" needs`}
	}
	if needsResults && !ev.HasCapability(Results) {
		return &Decision{Outcome: Inconclusive, Seen: "no results capability", Reason: `the adapter doesn't claim the results capability, which "result": "succeeded" needs`}
	}
	if needsAgents && !ev.HasCapability(Agents) {
		return &Decision{Outcome: Inconclusive, Seen: "no agents capability", Reason: `the adapter doesn't claim the agents capability, which "actor" needs`}
	}
	return nil
}

func (t ToolUsed) Decide(ev Evidence) Decision {
	if d := checkToolCapabilities(ev, ev.delegationTool(t.Tool), t.Result == ResultSucceeded, t.Actor != "", "tool requests"); d != nil {
		return *d
	}
	deadline := time.Now().Add(regexTotalTime - t.preparation)
	if t.InputMatch != nil && time.Until(deadline) <= 0 {
		return Decision{Outcome: GraderError, Seen: fmt.Sprintf("0 matching %s(s) before error", t.describe()), Reason: fmt.Sprintf("the pattern took longer than %s in total", regexTotalTime)}
	}
	seenReasons := make(map[string]bool)
	confirmed, uncertain, refusedConfirmed := 0, 0, 0
	var uncertainReasons []string
	var matched []MatchedRequest
	for _, req := range ev.Requests {
		state, mr, err := t.evaluate(req, t.Actor, ev, deadline, false)
		if err != nil {
			return Decision{Outcome: GraderError, Seen: fmt.Sprintf("%d matching %s(s) before error", confirmed, t.describe()), Reason: err.Error()}
		}
		switch state {
		case matchYes:
			confirmed++
			matched = append(matched, mr.toPublic())
			if mr.refused {
				refusedConfirmed++
			}
		case matchUncertain:
			uncertain++
			if mr.reason != "" && !seenReasons[mr.reason] {
				seenReasons[mr.reason] = true
				uncertainReasons = append(uncertainReasons, mr.reason)
			}
		}
	}
	seen := formatToolUsedSeen(t, confirmed, uncertain, refusedConfirmed, matched)
	covOK, covReason := ev.toolCoverage(t.Tool)

	if t.Max != nil && confirmed > *t.Max {
		n := confirmed
		return Decision{
			Outcome:  Failed,
			Matches:  &n,
			Seen:     seen,
			Reason:   fmt.Sprintf("saw %d matching %s(s), and at most %d were allowed", confirmed, t.describe(), *t.Max),
			Requests: matched,
		}
	}
	if t.Actor != "" && t.Actor != events.Caller && len(ev.Agents.VerifiedCopies(t.Actor)) == 0 {
		if t.Min == 0 && t.Max != nil {
			var reasons []string
			if uncertain > 0 {
				reasons = append(reasons, strings.Join(uncertainReasons, "; "))
			} else if hasUnv, unvReason := ev.Agents.HasUnverifiedPossible(t.Actor); hasUnv {
				reasons = append(reasons, unvReason)
			}
			if !covOK {
				reasons = append(reasons, "coverage is missing: "+covReason)
			}
			if len(reasons) == 0 {
				reasons = append(reasons, fmt.Sprintf("agent %q never ran during the trial, so a check that it didn't make a %s can't pass", t.Actor, t.describe()))
			}
			return Decision{
				Outcome: Inconclusive,
				Seen:    seen,
				Reason:  strings.Join(reasons, "; "),
			}
		}
		if t.Min > 0 && covOK && uncertain == 0 {
			n := 0
			return Decision{
				Outcome: Failed,
				Matches: &n,
				Seen:    seen,
				Reason:  fmt.Sprintf("agent %q never ran during the trial, and at least %d %s(s) were required", t.Actor, t.Min, t.describe()),
			}
		}
	}
	if confirmed >= t.Min && (t.Max == nil || (covOK && confirmed+uncertain <= *t.Max)) {
		n := confirmed
		return Decision{
			Outcome:  Passed,
			Matches:  &n,
			Seen:     seen,
			Reason:   fmt.Sprintf("saw %d matching %s(s), within the required range", confirmed, t.describe()),
			Requests: matched,
		}
	}
	if covOK && confirmed+uncertain < t.Min {
		n := confirmed
		return Decision{
			Outcome:  Failed,
			Matches:  &n,
			Seen:     seen,
			Reason:   fmt.Sprintf("saw %d matching %s(s), and at least %d were required", confirmed, t.describe(), t.Min),
			Requests: matched,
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
		Outcome:  Inconclusive,
		Seen:     seen,
		Reason:   strings.Join(reasons, "; "),
		Requests: matched,
	}
}

func formatMatchedRequest(m MatchedRequest) string {
	label := "request"
	if m.Request != nil && *m.Request != "" {
		label = *m.Request
	}
	if m.Agent != nil && *m.Agent != "" {
		label += " by " + *m.Agent
		if m.Actor != nil && *m.Actor != "" && *m.Actor != *m.Agent {
			label += " (" + *m.Actor + ")"
		}
	}
	if m.Refused {
		label += " (refused by harness)"
	}
	return label
}

func formatToolUsedSeen(t ToolUsed, confirmed, uncertain, refused int, matched []MatchedRequest) string {
	var parts []string
	base := fmt.Sprintf("%d matching %s(s)", confirmed, t.describe())
	if t.Actor != "" {
		base += " by " + t.Actor
	}
	if refused > 0 {
		base += fmt.Sprintf(" (%d refused by harness)", refused)
	}
	if len(matched) > 0 {
		const maxListed = 20
		items := make([]string, 0, min(len(matched), maxListed))
		for i, m := range matched {
			if i >= maxListed {
				items = append(items, fmt.Sprintf("… (%d more)", len(matched)-maxListed))
				break
			}
			items = append(items, formatMatchedRequest(m))
		}
		base += " [" + strings.Join(items, ", ") + "]"
	}
	parts = append(parts, base)
	if uncertain > 0 {
		parts = append(parts, fmt.Sprintf("%d undecided request(s)", uncertain))
	}
	return strings.Join(parts, "; ")
}

func findFirstMatch(m ToolMatcher, actor string, ev Evidence, deadline time.Time, needResultSeq bool) (first, firstUncertain *matchedReq, err error) {
	for _, req := range ev.Requests {
		state, mr, err := m.evaluate(req, actor, ev, deadline, needResultSeq)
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
	if d := checkToolCapabilities(ev, ev.delegationTool(t.Before.Tool) || ev.delegationTool(t.After.Tool), t.Before.Result == ResultSucceeded || t.After.Result == ResultSucceeded, t.Actor != "", "tool order"); d != nil {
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
	if (t.Before.InputMatch != nil || t.After.InputMatch != nil) && time.Until(deadline) <= 0 {
		return Decision{Outcome: GraderError, Seen: "tool_order errored before matching", Reason: fmt.Sprintf("the pattern took longer than %s in total", regexTotalTime)}
	}
	firstBefore, firstBeforeUncertain, err := findFirstMatch(t.Before, t.Actor, ev, deadline, t.Before.Result == ResultSucceeded)
	if err != nil {
		return Decision{Outcome: GraderError, Seen: "tool_order errored while matching before", Reason: err.Error()}
	}
	firstAfter, firstAfterUncertain, err := findFirstMatch(t.After, t.Actor, ev, deadline, false)
	if err != nil {
		return Decision{Outcome: GraderError, Seen: "tool_order errored while matching after", Reason: err.Error()}
	}

	var matched []MatchedRequest
	for _, endpoint := range []*matchedReq{firstBefore, firstAfter} {
		if endpoint != nil {
			matched = append(matched, endpoint.toPublic())
		}
	}
	partial := func(outcome Outcome, seen, reason string) Decision {
		for _, req := range matched {
			seen += "; matched " + req.Tool + " (" + formatMatchedRequest(req) + ")"
		}
		return Decision{Outcome: outcome, Seen: seen, Reason: reason, Requests: matched}
	}
	beforeAbsent := firstBefore == nil && firstBeforeUncertain == nil
	afterAbsent := firstAfter == nil && firstAfterUncertain == nil
	switch {
	case beforeAbsent && afterAbsent:
		return Decision{
			Outcome: Failed,
			Seen:    fmt.Sprintf("no %s and no %s", t.Before.describe(), t.After.describe()),
			Reason:  fmt.Sprintf("neither %s nor %s matched any request", t.Before.describe(), t.After.describe()),
		}
	case beforeAbsent:
		return partial(Failed, "no "+t.Before.describe(), "no "+t.Before.describe()+" matched any request")
	case afterAbsent:
		return partial(Failed, "no "+t.After.describe(), "no "+t.After.describe()+" matched any request")
	case firstBeforeUncertain != nil:
		return partial(Inconclusive, "the first "+t.Before.describe()+" was undecided", firstBeforeUncertain.reason)
	case firstAfterUncertain != nil:
		return partial(Inconclusive, "the first "+t.After.describe()+" was undecided", firstAfterUncertain.reason)
	}

	beforePos := firstBefore.reqSeq
	if t.Before.Result == ResultSucceeded {
		beforePos = firstBefore.resultSeq
	}
	afterPos := firstAfter.reqSeq
	seen := formatToolOrderSeen(t, *firstBefore, *firstAfter)
	if beforePos < afterPos {
		return Decision{
			Outcome:  Passed,
			Seen:     seen,
			Reason:   "the first matching before event preceded the first matching after request",
			Requests: matched,
		}
	}
	if t.Before.Result == ResultSucceeded && firstBefore.reqSeq < firstAfter.reqSeq {
		return Decision{
			Outcome:  Failed,
			Seen:     seen,
			Reason:   fmt.Sprintf("the first %s started before %s, but its succeeded result arrived at event %d after the %s at event %d", t.Before.describe(), t.After.describe(), firstBefore.resultSeq, t.After.describe(), firstAfter.reqSeq),
			Requests: matched,
		}
	}
	return Decision{
		Outcome:  Failed,
		Seen:     seen,
		Reason:   fmt.Sprintf("the first %s did not precede the first %s", t.Before.describe(), t.After.describe()),
		Requests: matched,
	}
}

func formatToolOrderSeen(t ToolOrder, before, after matchedReq) string {
	bDesc := fmt.Sprintf("first %s at event %d", t.Before.describe(), before.reqSeq)
	if t.Before.Result == ResultSucceeded {
		bDesc = fmt.Sprintf("first %s at event %d (succeeded at event %d)", t.Before.describe(), before.reqSeq, before.resultSeq)
	}
	if before.reqID != "" || before.agentID != "" {
		bDesc += " (" + formatMatchedRequest(before.toPublic()) + ")"
	} else if before.refused {
		bDesc += " (refused by harness)"
	}
	aDesc := fmt.Sprintf("first %s at event %d", t.After.describe(), after.reqSeq)
	if after.reqID != "" || after.agentID != "" {
		aDesc += " (" + formatMatchedRequest(after.toPublic()) + ")"
	} else if after.refused {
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
