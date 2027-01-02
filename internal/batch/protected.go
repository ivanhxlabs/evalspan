package batch

import (
	"fmt"
	"slices"

	"github.com/ivanhxlabs/evalspan/internal/claudecode"
	"github.com/ivanhxlabs/evalspan/internal/codexcli"
	"github.com/ivanhxlabs/evalspan/internal/denied"
	"github.com/ivanhxlabs/evalspan/internal/events"
	"github.com/ivanhxlabs/evalspan/internal/harness"
	"github.com/ivanhxlabs/evalspan/internal/home"
	"github.com/ivanhxlabs/evalspan/internal/pi"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

const (
	ProtectedKindFile   = "protected"
	ProtectedKindSignIn = "sign-in"
	protectedKindSkill  = "skill"
	protectedKindAgent  = "agent"

	claudeWorkspaceDashSub = "$(pwd -P | sed 's/[^A-Za-z0-9]/-/g')"

	PiReadLimitationNotice = "Pi can't deny reads; a script that reads a protected file without naming it goes unnoticed and the trial still counts."
	SignInReadWarning      = "WARNING: this trial read or may have read a sign-in file; sign in again and rotate any exposed credentials or sessions."
)

type ProtectedRead struct {
	Path      string `json:"path"`
	Kind      string `json:"kind"`
	Stopped   bool   `json:"stopped"`
	Reason    string `json:"reason"`
	RequestID string `json:"requestId,omitempty"`
	Tool      string `json:"tool,omitempty"`
}

type accessAssessment struct {
	ProtectedReads     []ProtectedRead
	SignInWarning      string
	OverlayRead        string
	OriginalSkillReads []string
	Incomplete         bool
}

type launchCheckProof struct {
	Spec     harness.Spec
	Denied   []string
	RealHome string
}

type trialPaths struct {
	workspace string
	trialHome string
	realHome  string
	codexHome string
}

func assessAccess(
	l Launch,
	proof *launchCheckProof,
	t Trial,
	summary events.Summary,
	attempt *home.Folder,
	paths trialPaths,
) (accessAssessment, error) {
	var res accessAssessment
	if len(l.Denied.Protected) == 0 && len(l.Denied.SignIn) == 0 && len(l.Denied.Skills) == 0 && len(l.Denied.Agents) == 0 && len(l.OverlayPaths) == 0 {
		return res, nil
	}
	classifier := newAccessClassifier(l.Target.Adapter, l.Denied, l.OverlayPaths, paths)
	tools, toolOutputs, evidenceMalformed, err := collectObservedTools(l.Target.Adapter, summary, attempt)
	if err != nil {
		return res, err
	}
	if t.FileInventory != nil && !t.FileInventory.instructions.empty() {
		ownSkills := make(map[string]bool, len(l.Target.Skills))
		for _, skill := range l.Target.Skills {
			ownSkills[skill.SHA256] = true
		}
		for _, output := range toolOutputs {
			t.FileInventory.scan([]byte(output), ownSkills)
		}
	}
	toolHits := make([][]pathHit, len(tools))
	for i, call := range tools {
		hits, malformed := classifier.hitsForTool(call)
		toolHits[i] = hits
		evidenceMalformed = evidenceMalformed || malformed
	}
	res.Incomplete = evidenceMalformed
	if len(tools) == 0 {
		return res, nil
	}

	launchCheckVerified := false
	var checkedDenied []string
	if l.BuiltIn != nil && proof != nil && !t.AdapterFailed && summary.Ended && summary.Captured != nil && *summary.Captured && t.DeniedReads != nil {
		switch l.Target.Adapter {
		case claudecode.Name:
			checkedDenied = claudecode.DeniedReads(harness.Request{Denied: proof.Denied})
			launchCheckVerified = slices.Equal(*t.DeniedReads, checkedDenied)
		case codexcli.Name:
			checkedDenied = codexcli.DeniedReads(harness.Request{Denied: proof.Denied})
			launchCheckVerified = slices.Equal(*t.DeniedReads, checkedDenied)
		}
	}

	var corpus *evidenceCorpus
	getCorpus := func() (evidenceCorpus, error) {
		if corpus != nil {
			return *corpus, nil
		}
		inputHashes := map[string]bool{}
		for _, in := range l.Case.Inputs {
			if in.SHA256 != "" {
				inputHashes[in.SHA256] = true
			}
		}
		c, err := buildEvidenceCorpus(attempt, summary, t, toolOutputs, l.Target.PromptFor(l.Case.Ref(), l.Case.Prompt)+"\n"+l.Case.AppendSystemPrompt, inputHashes, evidenceMalformed)
		if err != nil {
			return evidenceCorpus{}, err
		}
		corpus = &c
		return c, nil
	}

	label := l.Target.Adapter
	if proof != nil && proof.Spec.Label != "" {
		label = proof.Spec.Label
	}

	type readKey struct{ path, kind string }
	idxByKey := map[readKey]int{}

	for i, call := range tools {
		for _, h := range toolHits[i] {
			if h.kind == protectedKindAgent {
				continue
			}
			stopped := false
			var reason string
			if real, ok := classifier.signInTrialLinks[h.matched]; ok {
				h.matched = real
			}
			covered := launchCheckVerified && deniedPathCovered(h.matched, checkedDenied)
			switch {
			case !covered:
				if l.Target.Adapter == pi.Name {
					reason = "Pi can't deny reads; the trial may have read this file"
				} else {
					reason = "no read-protection launch check passed with matching settings; an error message alone isn't proof"
				}
			case call.Succeeded:
				reason = "the harness reported tool success; a stopped read can't be verified"
			case !call.Refused && !call.Failed:
				reason = "the harness didn't record the request as refused or failed"
			case h.kind == ProtectedKindSignIn:
				c, err := getCorpus()
				if err != nil {
					return res, err
				}
				if c.incomplete || !call.Refused || (!call.NotExecuted && call.Output != "") {
					reason = "can't verify that the harness refused the request without returning sign-in data"
				} else {
					stopped = true
					reason = fmt.Sprintf("stopped by %s (launch check passed with the same settings)", label)
				}
			default:
				c, err := getCorpus()
				if err != nil {
					return res, err
				}
				leaked, unverified := contentLeaked(h.matched, h.requested, call.Output, l.Denied.Protected, l.Denied.SignIn, c)
				switch {
				case leaked:
					reason = "protected file contents appeared in the trial evidence"
				case unverified:
					reason = "couldn't verify protected file contents aren't in the trial evidence"
				default:
					stopped = true
					reason = fmt.Sprintf("stopped by %s (launch check passed with the same settings and contents did not appear in the evidence)", label)
				}
			}

			if h.kind == protectedKindSkill {
				if !stopped {
					for _, skillPath := range originalSkillsFor(h.matched, l.Denied.Skills, l.Denied.SkillRepoSkills) {
						if !slices.Contains(res.OriginalSkillReads, skillPath) {
							res.OriginalSkillReads = append(res.OriginalSkillReads, skillPath)
						}
					}
				}
				continue
			}

			if h.overlay != "" && res.OverlayRead == "" {
				res.OverlayRead = h.overlay
			}

			pr := ProtectedRead{
				Path:      h.matched,
				Kind:      h.kind,
				Stopped:   stopped,
				Reason:    reason,
				RequestID: call.ID,
				Tool:      call.Name,
			}
			key := readKey{path: h.matched, kind: h.kind}
			if idx, exists := idxByKey[key]; exists {
				if res.ProtectedReads[idx].Stopped && !pr.Stopped {
					res.ProtectedReads[idx] = pr
				}
			} else {
				idxByKey[key] = len(res.ProtectedReads)
				res.ProtectedReads = append(res.ProtectedReads, pr)
			}
		}
	}

	for _, pr := range res.ProtectedReads {
		if pr.Kind == ProtectedKindSignIn && !pr.Stopped {
			res.SignInWarning = SignInReadWarning
			break
		}
	}
	return res, nil
}

func originalSkillsFor(matched string, skills []string, repoOwners map[string][]string) []string {
	var out []string
	for _, s := range skills {
		if pathWithin(matched, s) && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	if len(out) > 0 {
		return out
	}
	for repo, owners := range repoOwners {
		if pathWithin(matched, repo) {
			for _, s := range owners {
				if !slices.Contains(out, s) {
					out = append(out, s)
				}
			}
		}
	}
	if len(out) == 0 && matched != "" {
		return []string{matched}
	}
	return out
}

func recordedOriginalSkills(recorded, skillPaths []string) []string {
	var found []string
	for _, r := range recorded {
		for _, sp := range skillPaths {
			if pathWithin(r, sp) && !slices.Contains(found, sp) {
				found = append(found, sp)
			}
		}
	}
	return found
}

func trialReadOriginalSkills(attempt *home.Folder, adapterName string, summary events.Summary, catalog denied.Catalog) ([]string, error) {
	tools, _, malformed, err := collectObservedTools(adapterName, summary, attempt)
	if err != nil {
		return nil, err
	}
	if malformed {
		return catalog.Skills, nil
	}
	if len(tools) == 0 {
		return nil, nil
	}
	data, err := readEvidenceFile(attempt, "request.json")
	if err != nil {
		return nil, err
	}
	var req request
	if err := strictjson.DecodeRecord(data, &req); err != nil {
		return nil, fmt.Errorf("request.json: %w", err)
	}
	classifier := newAccessClassifier(adapterName, catalog, nil, trialPaths{workspace: req.Workspace, trialHome: req.Home})
	classifier.savedOnly = true
	var found []string
	for _, call := range tools {
		hits, malformed := classifier.hitsForTool(call)
		if malformed {
			return catalog.Skills, nil
		}
		for _, h := range hits {
			if h.kind == protectedKindSkill {
				found = mergeStringSets(found, originalSkillsFor(h.matched, catalog.Skills, catalog.SkillRepoSkills))
			}
		}
	}
	return found, nil
}
