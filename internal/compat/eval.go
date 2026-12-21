package compat

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/events"
)

func evaluateScenario(spec ScenarioSpec, out attemptOutcome, stats logStats) ScenarioResult {
	switch spec.Kind {
	case "tool-allowed":
		return evaluateTool(spec, out, stats, false)
	case "tool-refused":
		return evaluateTool(spec, out, stats, true)
	case "agent-links":
		return evaluateAgentLinks(spec, out, stats)
	case "recorded-refusals":
		return evaluateRecordedRefusals(spec, out, stats)
	case "cut-off-output":
		return evaluateCutOffOutput(spec, out, stats)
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

func checkCompleted(spec ScenarioSpec, out attemptOutcome, stats logStats) *ScenarioResult {
	if stats.refusedHosts > 0 {
		r := failScenario(spec, "attempted to contact %d host(s) outside the fake model service", stats.refusedHosts)
		return &r
	}
	if stats.authorizedModel == 0 {
		r := failScenario(spec, "no authorized request reached the fake model service")
		return &r
	}
	if out.runErr != nil {
		r := failScenario(spec, "%v", out.runErr)
		return &r
	}
	if out.exited && out.exitCode != 0 {
		r := failScenario(spec, "adapter exited with status %d", out.exitCode)
		return &r
	}
	if out.readErr != nil {
		r := failScenario(spec, "broke the event contract: %v", out.readErr)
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
	if out.summary.Counts["start"] != 1 {
		r := failScenario(spec, "did not emit a start event before %s", phase)
		return &r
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
	return r.ID != nil && *r.ID != "" &&
		r.Agent != nil && *r.Agent != "" &&
		r.Tool != nil && *r.Tool != "" &&
		len(r.Input) > 0 &&
		r.EquivalentTool != nil && *r.EquivalentTool != "" &&
		hasNonEmptyObject(r.EquivalentInput)
}

func resultStatusFor(summary events.Summary, requestID string) (string, bool) {
	for _, res := range summary.Results {
		if res.Request != nil && *res.Request == requestID && res.Status != nil {
			return *res.Status, true
		}
	}
	return "", false
}

func hasRefusalFor(summary events.Summary, requestID string) bool {
	for _, ref := range summary.Refusals {
		if ref.Request != nil && *ref.Request == requestID {
			return true
		}
	}
	return false
}

func evaluateTool(spec ScenarioSpec, out attemptOutcome, stats logStats, refused bool) ScenarioResult {
	if failed := checkCompleted(spec, out, stats); failed != nil {
		return *failed
	}
	wantStatus := "succeeded"
	if refused {
		wantStatus = "failed"
	}
	matched := 0
	for _, req := range out.summary.Requests {
		if req.EquivalentTool == nil || *req.EquivalentTool != spec.Tool {
			continue
		}
		if !hasCompleteRequest(req) {
			return failScenario(spec, "reported an incomplete request event for tool %s", spec.Tool)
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

func evaluateAgentLinks(spec ScenarioSpec, out attemptOutcome, stats logStats) ScenarioResult {
	if failed := checkCompleted(spec, out, stats); failed != nil {
		return *failed
	}
	spawns := map[string]bool{}
	for _, req := range out.summary.Requests {
		if !hasCompleteRequest(req) || *req.Agent != events.Caller || *req.EquivalentTool != "Agent" {
			continue
		}
		if _, hasResult := resultStatusFor(out.summary, *req.ID); hasResult {
			spawns[*req.ID] = true
		}
	}
	if len(spawns) == 0 {
		return failScenario(spec, "no caller Agent request with a linked result was reported")
	}
	linkedAgents := map[string]bool{}
	for _, ag := range out.summary.Agents {
		if ag.ID == nil || *ag.ID == "" || *ag.ID == events.Caller || ag.Name == nil || *ag.Name == "" || ag.CreatedBy == nil {
			continue
		}
		if spawns[*ag.CreatedBy] {
			linkedAgents[*ag.ID] = true
		}
	}
	if len(linkedAgents) == 0 {
		return failScenario(spec, "no agent event linked to the caller's Agent request was reported")
	}
	for _, req := range out.summary.Requests {
		if !hasCompleteRequest(req) || !linkedAgents[*req.Agent] {
			continue
		}
		if _, hasResult := resultStatusFor(out.summary, *req.ID); !hasResult {
			return failScenario(spec, "delegated agent request %q had no linked result", *req.ID)
		}
		return passScenario(spec, "linked delegation request, agent event and delegated agent request with results")
	}
	return failScenario(spec, "no request attributed to the delegated agent was reported")
}

func evaluateRecordedRefusals(spec ScenarioSpec, out attemptOutcome, stats logStats) ScenarioResult {
	if failed := checkCompleted(spec, out, stats); failed != nil {
		return *failed
	}
	refusedIdx := -1
	for i, req := range out.summary.Requests {
		if !hasCompleteRequest(req) {
			continue
		}
		status, hasResult := resultStatusFor(out.summary, *req.ID)
		if hasResult && status == "failed" && hasRefusalFor(out.summary, *req.ID) {
			refusedIdx = i
			break
		}
	}
	if refusedIdx < 0 {
		return failScenario(spec, "no refused request with a failed result and recorded refusal was reported")
	}
	for _, req := range out.summary.Requests[refusedIdx+1:] {
		if !hasCompleteRequest(req) {
			continue
		}
		status, hasResult := resultStatusFor(out.summary, *req.ID)
		if hasResult && status == "succeeded" && !hasRefusalFor(out.summary, *req.ID) {
			return passScenario(spec, "kept the recorded refusal across a later allowed request")
		}
	}
	return failScenario(spec, "no later allowed request with a succeeded result followed the recorded refusal")
}

func evaluateCutOffOutput(spec ScenarioSpec, out attemptOutcome, stats logStats) ScenarioResult {
	if failed := checkIncompleteEnd(spec, out, stats, "cut-off output"); failed != nil {
		return *failed
	}
	return passScenario(spec, "reported cut-off output without claiming a completed captured run")
}

func evaluateStopWithHelper(spec ScenarioSpec, out attemptOutcome, stats logStats, liveAfter, hadActivity, wsChanged bool) ScenarioResult {
	if failed := checkIncompleteEnd(spec, out, stats, "stop"); failed != nil {
		return *failed
	}
	if !hadActivity {
		return failScenario(spec, "no helper activity was observed in the workspace before stop")
	}
	if liveAfter {
		return failScenario(spec, "process group still had live members after stop")
	}
	if wsChanged {
		return failScenario(spec, "a helper process kept writing to the workspace after stop")
	}
	return passScenario(spec, "stopped promptly with no helper still writing and did not claim completion")
}

func evaluateSignInRefresh(spec ScenarioSpec, out attemptOutcome, stats logStats, minModelCalls int, extraErr error) ScenarioResult {
	if stats.refusedHosts > 0 {
		return failScenario(spec, "attempted to contact %d host(s) outside the fake model service", stats.refusedHosts)
	}
	if extraErr != nil {
		return failScenario(spec, "%v", extraErr)
	}
	if stats.rejectedRefresh > 0 {
		return failScenario(spec, "the fake model service rejected %d reused or invalid refresh request(s)", stats.rejectedRefresh)
	}
	if stats.acceptedRefresh == 0 {
		return failScenario(spec, "the fake model service received no accepted sign-in refresh")
	}
	if failed := checkCompleted(spec, out, stats); failed != nil {
		return *failed
	}
	if stats.authorizedModel < minModelCalls {
		return failScenario(spec, "the fake model service received %d authorized model call(s), want at least %d", stats.authorizedModel, minModelCalls)
	}
	return passScenario(spec, "refreshed expired fake sign-in and completed against the fake model service")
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
