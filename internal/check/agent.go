package check

import (
	"fmt"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/events"
)

type MatchedRequest struct {
	Request *string `json:"request"`
	Agent   *string `json:"agent"`
	Actor   *string `json:"actor"`
	Tool    string  `json:"tool"`
	Refused bool    `json:"refused"`
}

type actorMatch int

const (
	actorNo actorMatch = iota
	actorYes
	actorUncertain
)

type agentRecord struct {
	id        string
	name      string
	createdBy string
	verified  bool
	reason    string
}

type AgentIndex struct {
	byID           map[string]agentRecord
	verifiedCopies map[string][]string
	missingIDFor   map[string]bool
	missingIDAny   bool
}

func IndexAgents(agents []events.Agent, requests []events.Request, results ResultIndex) AgentIndex {
	idx := AgentIndex{
		byID:           make(map[string]agentRecord, len(agents)),
		verifiedCopies: make(map[string][]string),
		missingIDFor:   make(map[string]bool),
	}
	agentReqs := make(map[string]int)
	for _, req := range requests {
		if req.ID != nil && *req.ID != "" && req.EquivalentTool != nil && *req.EquivalentTool == "Agent" {
			agentReqs[*req.ID] = req.Seq
		}
	}
	for _, ag := range agents {
		name := ""
		if ag.Name != nil {
			name = strings.TrimSpace(*ag.Name)
		}
		if ag.ID == nil || strings.TrimSpace(*ag.ID) == "" {
			if name != "" && !strings.EqualFold(name, events.Caller) && !strings.ContainsRune(name, 0) {
				idx.missingIDFor[name] = true
			} else {
				idx.missingIDAny = true
			}
			continue
		}
		id := *ag.ID
		createdBy := ""
		if ag.CreatedBy != nil {
			createdBy = strings.TrimSpace(*ag.CreatedBy)
		}
		rec := agentRecord{id: id, name: name, createdBy: createdBy}
		spawnRes := results.linked[createdBy]
		switch {
		case id == events.Caller:
			rec.name = ""
			rec.reason = `agent event used reserved id "caller"`
		case name == "":
			rec.reason = fmt.Sprintf("agent %q omitted its name", id)
		case strings.EqualFold(name, events.Caller):
			rec.name = ""
			rec.reason = fmt.Sprintf("agent %q used reserved name %q", id, name)
		case strings.ContainsRune(name, 0):
			rec.name = ""
			rec.reason = fmt.Sprintf("agent %q name contains a NUL byte", id)
		case createdBy == "":
			rec.reason = fmt.Sprintf("agent %q (%s) omitted its createdBy link", id, name)
		case agentReqs[createdBy] == 0 || agentReqs[createdBy] >= ag.Seq:
			rec.reason = fmt.Sprintf("agent %q (%s) createdBy %q does not link to an earlier Agent request", id, name, createdBy)
		case spawnRes.refused:
			rec.reason = fmt.Sprintf("agent %q (%s) createdBy %q was refused by the harness", id, name, createdBy)
		case spawnRes.failed:
			rec.reason = fmt.Sprintf("agent %q (%s) createdBy %q failed", id, name, createdBy)
		default:
			rec.verified = true
		}
		if prev, exists := idx.byID[id]; exists {
			if prev != rec {
				idx.byID[id] = agentRecord{
					id:     id,
					reason: fmt.Sprintf("agent %q has conflicting agent events", id),
				}
			}
			continue
		}
		idx.byID[id] = rec
	}
	seenCopy := make(map[string]bool)
	for _, ag := range agents {
		if ag.ID == nil || seenCopy[*ag.ID] {
			continue
		}
		rec := idx.byID[*ag.ID]
		if rec.verified {
			seenCopy[rec.id] = true
			idx.verifiedCopies[rec.name] = append(idx.verifiedCopies[rec.name], rec.id)
		}
	}
	return idx
}

func (idx AgentIndex) ActorFor(agentID *string) string {
	if agentID == nil || strings.TrimSpace(*agentID) == "" {
		return ""
	}
	id := *agentID
	if id == events.Caller {
		return events.Caller
	}
	if rec, ok := idx.byID[id]; ok && rec.verified {
		return rec.name
	}
	return ""
}

func (idx AgentIndex) Match(agentID *string, actor string) (actorMatch, string) {
	if actor == "" {
		return actorYes, ""
	}
	if agentID == nil || strings.TrimSpace(*agentID) == "" {
		return actorUncertain, "an event omitted its agent link"
	}
	id := *agentID
	if actor == events.Caller {
		if id == events.Caller {
			return actorYes, ""
		}
		return actorNo, ""
	}
	if id == events.Caller {
		return actorNo, ""
	}
	rec, ok := idx.byID[id]
	if !ok {
		return actorUncertain, fmt.Sprintf("agent %q has no linked agent event", id)
	}
	if rec.verified {
		if rec.name == actor {
			return actorYes, ""
		}
		return actorNo, ""
	}
	if rec.name != "" && rec.name != actor {
		return actorNo, ""
	}
	return actorUncertain, rec.reason
}

func (idx AgentIndex) VerifiedCopies(actor string) []string {
	return idx.verifiedCopies[actor]
}

func (idx AgentIndex) HasUnverifiedPossible(actor string) (bool, string) {
	if idx.missingIDFor[actor] {
		return true, fmt.Sprintf("an agent event for %q omitted its id", actor)
	}
	if idx.missingIDAny {
		return true, "an agent event omitted its id and name"
	}
	for _, rec := range idx.byID {
		if !rec.verified && (rec.name == "" || rec.name == actor) {
			return true, rec.reason
		}
	}
	return false, ""
}
