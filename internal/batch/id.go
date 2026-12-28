package batch

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

type IDKind string

const (
	IDBatch      IDKind = "batch"
	IDEvaluation IDKind = "evaluation"
	IDTrial      IDKind = "trial"
	IDFinding    IDKind = "finding"
	IDEvidence   IDKind = "evidence"
)

type ParsedID struct {
	Kind    IDKind
	Raw     string
	BatchID string
	Digest  string
}

var typedIDPattern = regexp.MustCompile(`^(evaluation|trial|finding|evidence)-([0-9]{8}-[0-9]{6}-[0-9a-f]{8})-([0-9a-f]{16})$`)

func ParseID(raw string) (ParsedID, bool) {
	if ValidID(raw) {
		return ParsedID{Kind: IDBatch, Raw: raw, BatchID: raw}, true
	}
	m := typedIDPattern.FindStringSubmatch(raw)
	if m == nil {
		return ParsedID{}, false
	}
	return ParsedID{
		Kind:    IDKind(m[1]),
		Raw:     raw,
		BatchID: "b-" + m[2],
		Digest:  m[3],
	}, true
}

func batchSuffix(batchID string) string {
	return strings.TrimPrefix(batchID, "b-")
}

func shortDigest(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		_, _ = fmt.Fprintf(h, "%d:%s\x00", len(p), p)
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}

func EvaluationID(batchID, target string) string {
	return "evaluation-" + batchSuffix(batchID) + "-" + shortDigest("evaluation", target)
}

func TrialID(batchID, target, caseRef string, trial int) string {
	return "trial-" + batchSuffix(batchID) + "-" + shortDigest("trial", target, caseRef, strconv.Itoa(trial))
}

func FindingID(batchID, target, caseRef string, trial int, checkName string) string {
	return "finding-" + batchSuffix(batchID) + "-" + shortDigest("finding", target, caseRef, strconv.Itoa(trial), checkName)
}

func EvidenceID(batchID, target, caseRef string, trial int, kind, subkey string) string {
	return "evidence-" + batchSuffix(batchID) + "-" + shortDigest("evidence", target, caseRef, strconv.Itoa(trial), kind, subkey)
}
