package batch

import (
	"bytes"
	"errors"
	"fmt"
	"os"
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

	pathCoveredByLaunchCheck := func(matched string) bool {
		if !launchCheckVerified {
			return false
		}
		target := matched
		if realTarget, ok := classifier.signInTrialLinks[matched]; ok {
			target = realTarget
		}
		for _, d := range checkedDenied {
			if pathWithin(target, d) {
				return true
			}
		}
		return false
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
		c, err := buildEvidenceCorpus(attempt, summary, t, toolOutputs, l.Case.Prompt+"\n"+l.Case.AppendSystemPrompt, inputHashes, evidenceMalformed)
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

	for _, call := range tools {
		hits, inputMalformed := classifier.hitsForTool(call)
		if inputMalformed {
			evidenceMalformed = true
			corpus = nil
		}
		for _, h := range hits {
			if h.kind == protectedKindAgent {
				continue
			}
			stopped := false
			var reason string
			covered := pathCoveredByLaunchCheck(h.matched)
			switch {
			case !covered:
				if l.Target.Adapter == pi.Name {
					reason = "Pi can't deny reads; the trial may have read this file"
				} else {
					reason = "no read-protection launch check passed with matching settings; an error message alone isn't proof"
				}
			case call.Succeeded:
				reason = "the request succeeded without being stopped by the harness"
			case !call.Refused && !call.Failed:
				reason = "the harness didn't record the request as refused or failed"
			case h.kind == ProtectedKindSignIn:
				if evidenceMalformed {
					reason = "harness output was malformed; can't prove the sign-in read was stopped"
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

func trialReadOriginalSkills(folder *home.Folder, adapterName string, t Trial, skillPaths []string, realHome string, sc *savedCase) ([]string, error) {
	if len(skillPaths) == 0 {
		return nil, nil
	}
	var found []string
	addFound := func(p string) {
		for _, sp := range skillPaths {
			if pathWithin(p, sp) && !slices.Contains(found, sp) {
				found = append(found, sp)
			}
		}
	}
	repoOwners, err := denied.SkillRepositories(skillPaths, realHome)
	if err != nil {
		return nil, err
	}
	var skillRepos []string
	for repo := range repoOwners {
		skillRepos = append(skillRepos, repo)
	}
	slices.Sort(skillRepos)
	for _, recorded := range t.OriginalSkillReads {
		addFound(recorded)
		for _, owner := range originalSkillsFor(recorded, skillPaths, repoOwners) {
			addFound(owner)
		}
	}
	if len(found) == len(skillPaths) || folder == nil || t.Attempt == nil || t.AdapterFailed || t.Status == SetupError {
		return found, nil
	}
	attempts, err := folder.Sub("attempts", home.OpenExisting)
	if errors.Is(err, os.ErrNotExist) {
		return found, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = attempts.Close() }()
	attemptDir, err := attempts.Sub(fmt.Sprintf("%d", *t.Attempt), home.OpenExisting)
	if errors.Is(err, os.ErrNotExist) {
		return found, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = attemptDir.Close() }()

	var summary events.Summary
	eventsMalformed := false
	if evData, err := readEvidenceFile(attemptDir, "events.jsonl"); err == nil {
		s, err := events.Read(bytes.NewReader(evData))
		if err != nil {
			return nil, err
		}
		summary = s
	} else if errors.Is(err, errEvidenceTooLarge) {
		eventsMalformed = true
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	var paths trialPaths
	paths.realHome = realHome
	if reqData, err := readEvidenceFile(attemptDir, "request.json"); err == nil {
		var savedReq struct {
			Workspace string `json:"workspace"`
			Home      string `json:"home"`
		}
		if err := strictjson.DecodeOpen(reqData, &savedReq); err != nil {
			return nil, err
		}
		paths.workspace, paths.trialHome = savedReq.Workspace, savedReq.Home
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	tools, toolOutputs, evidenceMalformed, err := collectObservedTools(adapterName, summary, attemptDir)
	if err != nil {
		return nil, err
	}
	evidenceMalformed = evidenceMalformed || eventsMalformed
	if len(tools) == 0 {
		return found, nil
	}
	exclusions := t.Asked
	var inputHashes map[string]bool
	if sc != nil {
		if sc.AppendSystemPrompt != "" {
			exclusions = t.Asked + "\n" + sc.AppendSystemPrompt
		}
		for _, in := range sc.Inputs {
			if in.SHA256 != nil && *in.SHA256 != "" {
				if inputHashes == nil {
					inputHashes = map[string]bool{}
				}
				inputHashes[*in.SHA256] = true
			}
		}
	}
	corpus, err := buildEvidenceCorpus(attemptDir, summary, t, toolOutputs, exclusions, inputHashes, evidenceMalformed)
	if err != nil {
		return nil, err
	}
	classifier := newAccessClassifier(adapterName, denied.Catalog{Skills: skillPaths, SkillRepos: skillRepos, SkillRepoSkills: repoOwners}, nil, paths)
	for _, call := range tools {
		hits, inputMalformed := classifier.hitsForTool(call)
		if inputMalformed {
			corpus.incomplete = true
		}
		for _, h := range hits {
			if h.kind != protectedKindSkill {
				continue
			}
			deniedByLaunchCheck := (adapterName == claudecode.Name || adapterName == codexcli.Name) &&
				t.DeniedReads != nil && summary.Ended && summary.Captured != nil && *summary.Captured &&
				slices.ContainsFunc(*t.DeniedReads, func(d string) bool { return pathWithin(h.matched, d) })
			leaked, unverified := contentLeaked(h.matched, h.requested, call.Output, nil, nil, corpus)
			stopped := deniedByLaunchCheck && (call.Refused || call.Failed) && !call.Succeeded && !leaked && !unverified
			if !stopped {
				for _, owner := range originalSkillsFor(h.matched, skillPaths, repoOwners) {
					addFound(owner)
				}
			}
		}
	}
	return found, nil
}
