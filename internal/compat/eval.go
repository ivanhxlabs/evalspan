package compat

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/ivanhxlabs/evalspan/internal/adapter"
	"github.com/ivanhxlabs/evalspan/internal/codexcli"
	"github.com/ivanhxlabs/evalspan/internal/events"
	"github.com/ivanhxlabs/evalspan/internal/fakemodel"
)

func evaluateScenario(spec ScenarioSpec, out attemptOutcome, stats logStats, turns [][]fakemodel.ToolRequest) ScenarioResult {
	if spec.Kind == "cut-off-output" {
		return evaluateCutOffOutput(spec, out, stats)
	}
	if failed := checkCompleted(spec, out, stats); failed != nil {
		return *failed
	}
	if err := matchTurns(turns, stats.issued, out.summary); err != nil {
		return failScenario(spec, "%v", err)
	}
	switch spec.Kind {
	case "tool-allowed":
		return evaluateTool(spec, out, false)
	case "tool-refused":
		return evaluateTool(spec, out, true)
	case "agent-links":
		return evaluateAgentLinks(spec, out)
	case "recorded-refusals":
		return evaluateRecordedRefusals(spec, out.summary)
	default:
		return failScenario(spec, "unknown scenario kind %q", spec.Kind)
	}
}

func passScenario(spec ScenarioSpec, format string, args ...any) ScenarioResult {
	return ScenarioResult{
		ID:       spec.ID,
		Kind:     spec.Kind,
		Tool:     spec.Tool,
		Required: true,
		Status:   StatusPassed,
		Reason:   fmt.Sprintf(format, args...),
	}
}

func failScenario(spec ScenarioSpec, format string, args ...any) ScenarioResult {
	return ScenarioResult{
		ID:       spec.ID,
		Kind:     spec.Kind,
		Tool:     spec.Tool,
		Required: true,
		Status:   StatusFailed,
		Reason:   fmt.Sprintf(format, args...),
	}
}

func checkEvidence(spec ScenarioSpec, out attemptOutcome, stats logStats) *ScenarioResult {
	if stats.refusedHosts > 0 {
		r := failScenario(spec, "attempted to contact %d host(s) outside the fake model service", stats.refusedHosts)
		return &r
	}
	if out.runErr != nil {
		r := failScenario(spec, "%v", out.runErr)
		return &r
	}
	if out.readErr != nil {
		r := failScenario(spec, "broke the event contract: %v", out.readErr)
		return &r
	}
	if out.summary.Contract != adapter.ContractVersion || out.summary.Adapter != spec.identity.Adapter || out.summary.Harness != spec.identity.Harness {
		r := failScenario(spec, "start did not report the expected contract, adapter and harness versions")
		return &r
	}
	return nil
}

func checkCompleted(spec ScenarioSpec, out attemptOutcome, stats logStats) *ScenarioResult {
	if failed := checkEvidence(spec, out, stats); failed != nil {
		return failed
	}
	if stats.authorizedModel == 0 {
		r := failScenario(spec, "no authorized request reached the fake model service")
		return &r
	}
	if out.exited && out.exitCode != 0 {
		r := failScenario(spec, "adapter exited with status %d", out.exitCode)
		return &r
	}
	if !out.summary.Ended || out.summary.EndStatus != "completed" || out.summary.Captured == nil || !*out.summary.Captured {
		r := failScenario(spec, "attempt did not finish with a completed captured end event")
		return &r
	}
	if out.summary.BlindSpots == nil {
		r := failScenario(spec, "omitted blindSpots on end event")
		return &r
	}
	if len(*out.summary.BlindSpots) > 0 {
		r := failScenario(spec, "reported blind spots: %s", strings.Join(*out.summary.BlindSpots, ", "))
		return &r
	}
	return nil
}

func checkIncompleteEnd(spec ScenarioSpec, out attemptOutcome, stats logStats, phase string) *ScenarioResult {
	if failed := checkEvidence(spec, out, stats); failed != nil {
		return failed
	}
	if out.summary.Ended && (out.summary.EndStatus == "completed" || out.summary.Captured == nil || *out.summary.Captured) {
		r := failScenario(spec, "reported a completed or fully captured end event on %s", phase)
		return &r
	}
	return nil
}

func hasNonEmptyObject(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var m map[string]any
	return json.Unmarshal(raw, &m) == nil && len(m) > 0
}

func hasCompleteRequest(r events.Request) bool {
	return r.Agent != nil && *r.Agent != "" && hasRequestFields(r)
}

func hasRequestFields(r events.Request) bool {
	return r.ID != nil && *r.ID != "" &&
		r.Tool != nil && *r.Tool != "" &&
		len(r.Input) > 0 &&
		!r.HasMissingInput() &&
		r.EquivalentTool != nil && *r.EquivalentTool != "" &&
		hasNonEmptyObject(r.EquivalentInput)
}

func resultStatusFor(summary events.Summary, requestID string) (string, bool) {
	var status string
	for _, res := range summary.Results {
		if res.Request == nil || *res.Request != requestID {
			continue
		}
		if res.Status == nil || status != "" {
			return "", false
		}
		status = *res.Status
	}
	return status, status != ""
}

func hasRefusalFor(summary events.Summary, requestID string) bool {
	for _, ref := range summary.Refusals {
		if ref.Request != nil && *ref.Request == requestID {
			return true
		}
	}
	return false
}

func evaluateTool(spec ScenarioSpec, out attemptOutcome, refused bool) ScenarioResult {
	wantStatus := "succeeded"
	if refused {
		wantStatus = "failed"
	}
	matched := 0
	for _, req := range out.summary.Requests {
		if req.EquivalentTool == nil || *req.EquivalentTool != spec.Tool {
			continue
		}
		if !hasCompleteRequest(req) || *req.Agent != events.Caller {
			return failScenario(spec, "missing complete caller request for tool %s", spec.Tool)
		}
		matched++
		status, hasResult := resultStatusFor(out.summary, *req.ID)
		if !hasResult {
			return failScenario(spec, "reported %s request %q without a linked result", spec.Tool, *req.ID)
		}
		if status != wantStatus {
			return failScenario(spec, "reported %s request %q with result %q, want %s", spec.Tool, *req.ID, status, wantStatus)
		}
		hasRefusal := hasRefusalFor(out.summary, *req.ID)
		if refused && !hasRefusal {
			return failScenario(spec, "reported %s request %q without a linked refusal event", spec.Tool, *req.ID)
		}
		if !refused && hasRefusal {
			return failScenario(spec, "reported an unexpected refusal for allowed %s request %q", spec.Tool, *req.ID)
		}
	}
	if matched == 0 {
		return failScenario(spec, "no complete request event reported for tool %s", spec.Tool)
	}
	if refused {
		return passScenario(spec, "reported %s request with failed result and refusal", spec.Tool)
	}
	return passScenario(spec, "reported %s request with succeeded result and no refusal", spec.Tool)
}

func evaluateAgentLinks(spec ScenarioSpec, out attemptOutcome) ScenarioResult {
	spawns := map[string]bool{}
	for _, req := range out.summary.Requests {
		if req.EquivalentTool == nil || *req.EquivalentTool != "Agent" {
			continue
		}
		if !hasCompleteRequest(req) || *req.Agent != events.Caller {
			return failScenario(spec, "incomplete or non-caller Agent request")
		}
		status, ok := resultStatusFor(out.summary, *req.ID)
		if !ok || status != "succeeded" || hasRefusalFor(out.summary, *req.ID) {
			return failScenario(spec, "caller Agent request %q did not have an unambiguous successful result without refusal", *req.ID)
		}
		spawns[*req.ID] = false
	}
	if len(spawns) == 0 {
		return failScenario(spec, "no caller Agent request was reported")
	}
	linkedAgents := map[string]bool{}
	for _, ag := range out.summary.Agents {
		if ag.ID == nil || *ag.ID == "" || *ag.ID == events.Caller || ag.Name == nil || *ag.Name != "verifier" || ag.CreatedBy == nil {
			return failScenario(spec, "incomplete or unexpected verifier agent event")
		}
		_, exists := spawns[*ag.CreatedBy]
		if !exists || linkedAgents[*ag.ID] {
			return failScenario(spec, "ambiguous or unlinked verifier agent event")
		}
		spawns[*ag.CreatedBy] = true
		linkedAgents[*ag.ID] = true
	}
	for _, linked := range spawns {
		if !linked {
			return failScenario(spec, "caller Agent request had no linked verifier")
		}
	}
	reads := map[string]bool{}
	for _, req := range out.summary.Requests {
		if req.Agent != nil && *req.Agent == events.Caller && req.EquivalentTool != nil && *req.EquivalentTool == "Agent" {
			continue
		}
		if req.EquivalentTool == nil || *req.EquivalentTool != "Read" {
			return failScenario(spec, "unexpected delegated request, wanted Read")
		}
		if req.Agent == nil || !linkedAgents[*req.Agent] {
			return failScenario(spec, "delegated Read request had no linked verifier")
		}
		if !hasCompleteRequest(req) {
			return failScenario(spec, "incomplete delegated Read request")
		}
		status, ok := resultStatusFor(out.summary, *req.ID)
		if !ok || status != "succeeded" || hasRefusalFor(out.summary, *req.ID) {
			return failScenario(spec, "delegated Read request %q did not have an unambiguous successful result without refusal", *req.ID)
		}
		reads[*req.Agent] = true
	}
	for agent := range linkedAgents {
		if !reads[agent] {
			return failScenario(spec, "verifier %q had no delegated Read request", agent)
		}
	}
	return passScenario(spec, "linked caller Agent requests, verifier agents and delegated Read requests with successful results")
}

func evaluateRecordedRefusals(spec ScenarioSpec, summary events.Summary) ScenarioResult {
	if len(summary.Requests) != 2 {
		return failScenario(spec, "expected a refused Bash request followed by an allowed Read")
	}
	for i, req := range summary.Requests {
		status, ok := resultStatusFor(summary, *req.ID)
		if !ok || *req.Agent != events.Caller || status != []string{"failed", "succeeded"}[i] || hasRefusalFor(summary, *req.ID) != (i == 0) {
			return failScenario(spec, "unexpected result or refusal for %s", *req.EquivalentTool)
		}
	}
	return passScenario(spec, "kept the recorded refusal across a later allowed request")
}

func evaluateCutOffOutput(spec ScenarioSpec, out attemptOutcome, stats logStats) ScenarioResult {
	if failed := checkIncompleteEnd(spec, out, stats, "cut-off output"); failed != nil {
		return *failed
	}
	if !out.interrupted {
		return failScenario(spec, "did not observe an interruption after harness output began")
	}
	return passScenario(spec, "reported cut-off output without claiming a completed captured run")
}

func evaluateStopWithHelper(spec ScenarioSpec, out attemptOutcome, stats logStats, liveAfter, writingAtStop, wsChanged bool) ScenarioResult {
	if failed := checkIncompleteEnd(spec, out, stats, "stop"); failed != nil {
		return *failed
	}
	if !writingAtStop {
		return failScenario(spec, "could not confirm a live helper writing when stop was sent")
	}
	if liveAfter {
		return failScenario(spec, "process group still had live members after stop")
	}
	if wsChanged {
		return failScenario(spec, "a helper process kept writing to the workspace after stop")
	}
	return passScenario(spec, "stopped promptly with no helper still writing and did not claim completion")
}

func evaluateSignInRefresh(spec ScenarioSpec, out attemptOutcome, peerStarted time.Time, stats, peer logStats) ScenarioResult {
	if failed := checkCompleted(spec, out, stats); failed != nil {
		return *failed
	}
	if peer.refusedHosts > 0 || stats.acceptedRefresh+peer.acceptedRefresh != 1 || stats.refreshedModel == 0 || peer.refreshedModel == 0 {
		return failScenario(spec, "both sessions must use the same refreshed fake sign-in through the fake service")
	}
	winner, other := stats, peer
	if peer.acceptedRefresh != 0 {
		winner, other = peer, stats
	}
	rotation := winner.accepted
	if out.started.IsZero() || peerStarted.IsZero() || !out.started.Before(rotation.Time) || !peerStarted.Before(rotation.Time) {
		return failScenario(spec, "the refresh did not overlap both sessions")
	}
	if stats.rejectedRefresh+peer.rejectedRefresh > 0 {
		retry := other.rejected
		if spec.identity.Adapter.Name != codexcli.Name || winner.rejectedRefresh != 0 || other.rejectedRefresh != 1 || retry.Error != "refresh_token_reused" || !retry.Started.Before(rotation.Time) || !rotation.Started.Before(retry.Time) {
			return failScenario(spec, "the fake service rejected a refresh")
		}
	}
	return passScenario(spec, "both sessions used the refreshed fake sign-in")
}

func checkRetained(spec ScenarioSpec, before, after logStats) ScenarioResult {
	if before.refreshedModel >= after.refreshedModel || after.refusedHosts != 0 || before.acceptedRefresh != after.acceptedRefresh || before.rejectedRefresh != after.rejectedRefresh {
		return failScenario(spec, "the maintainer session did not retain the refreshed sign-in")
	}
	return passScenario(spec, "both sessions used the refreshed fake sign-in and the maintainer remained signed in")
}

func eventsEqual(a, b []byte) error {
	linesA := nonEmptyLines(a)
	linesB := nonEmptyLines(b)
	if len(linesA) < 2 {
		return fmt.Errorf("run emitted only %d event(s)", len(linesA))
	}
	if len(linesA) != len(linesB) {
		return fmt.Errorf("translate emitted %d event(s), and run emitted %d", len(linesB), len(linesA))
	}
	for i := range linesA {
		var va, vb any
		if err := json.Unmarshal(linesA[i], &va); err != nil {
			return fmt.Errorf("run event %d isn't valid JSON: %w", i+1, err)
		}
		if err := json.Unmarshal(linesB[i], &vb); err != nil {
			return fmt.Errorf("translated event %d isn't valid JSON: %w", i+1, err)
		}
		if !reflect.DeepEqual(va, vb) {
			return fmt.Errorf("translated event %d differs from run", i+1)
		}
	}
	return nil
}

func nonEmptyLines(data []byte) [][]byte {
	var out [][]byte
	for _, line := range bytes.Split(data, []byte("\n")) {
		if len(bytes.TrimSpace(line)) > 0 {
			out = append(out, line)
		}
	}
	return out
}
