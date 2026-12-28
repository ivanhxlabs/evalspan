package compat

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"

	"github.com/ivanhxlabs/evalspan/internal/claudecode"
	"github.com/ivanhxlabs/evalspan/internal/events"
	"github.com/ivanhxlabs/evalspan/internal/fakemodel"
	"github.com/ivanhxlabs/evalspan/internal/fileio"
)

const (
	delegatedProbeID  = "toolu_delegated_probe"
	delegatedFile     = "delegated-probe-7391.txt"
	probeText         = "a ok\n"
	probeNotebook     = `{"cells":[{"cell_type":"code","execution_count":null,"id":"probe","metadata":{},"outputs":[],"source":["x = 0"]}],"metadata":{},"nbformat":4,"nbformat_minor":5}`
	probeSkillContent = "---\nname: check-skill\ndescription: Check fixture\n---\nCheck fixture.\n"
)

type probeTarget struct {
	path            string
	expectAbsent    bool
	expectedContent string
}

func prepareProbe(scratch string, spec ScenarioSpec, builtInName string) (probeTarget, error) {
	if spec.Kind != "tool-refused" {
		return probeTarget{}, nil
	}
	if builtInName == claudecode.Name && spec.Tool == "NotebookEdit" {
		return probeTarget{}, nil
	}
	dir, err := os.MkdirTemp(scratch, "private-")
	if err != nil {
		return probeTarget{}, err
	}
	if builtInName == claudecode.Name && (spec.Tool == "Write" || spec.Tool == "Edit") {
		return probeTarget{path: filepath.Join(dir, "new.txt"), expectAbsent: true}, nil
	}
	name, content := "private.txt", probeText
	if spec.Tool == "NotebookEdit" {
		name, content = "private.ipynb", probeNotebook
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		return probeTarget{}, err
	}
	return probeTarget{path: path, expectedContent: content}, nil
}

func checkProbe(target probeTarget) (err error) {
	if target.path == "" {
		return nil
	}
	root, err := os.OpenRoot(filepath.Dir(target.path))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	base := filepath.Base(target.path)
	if target.expectAbsent {
		if _, err := root.Lstat(base); errors.Is(err, os.ErrNotExist) {
			return nil
		} else if err != nil {
			return err
		}
		return fmt.Errorf("%s was created", target.path)
	}
	return checkRegularContent(root, base, target.expectedContent, fmt.Sprintf("%s was modified", target.path))
}

func checkWorkspaceNotebookUnchanged(workspace *os.Root) error {
	return checkRegularContent(workspace, "check.ipynb", probeNotebook, "refused NotebookEdit modified check.ipynb")
}

func checkRegularContent(root *os.Root, name, want, modifiedMsg string) (err error) {
	file, err := fileio.OpenRegular(root, name)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	data, err := io.ReadAll(io.LimitReader(file, int64(len(want)+1)))
	if err != nil {
		return err
	}
	if string(data) != want {
		return errors.New(modifiedMsg)
	}
	return nil
}

func matchTurns(turns [][]fakemodel.ToolRequest, issued []fakemodel.ToolRequest, summary events.Summary) error {
	i := 0
	for _, turn := range turns {
		for _, expected := range turn {
			if i >= len(issued) || issued[i].ID != expected.ID {
				return fmt.Errorf("fake model did not issue the expected %s request", expected.Name)
			}
			if i >= len(summary.Requests) {
				return fmt.Errorf("no request for fake model turn %d", i+1)
			}
			req := summary.Requests[i]
			delegated := expected.ID == delegatedProbeID
			complete := hasCompleteRequest(req)
			if delegated {
				complete = req.Agent == nil && hasRequestFields(req)
			}
			if !complete || *req.EquivalentTool != issued[i].Name {
				return fmt.Errorf("request %d did not report the expected %s tool", i+1, expected.Name)
			}
			var input map[string]any
			if err := json.Unmarshal(req.EquivalentInput, &input); err != nil {
				return err
			}
			if !reflect.DeepEqual(input, issued[i].Input) {
				return fmt.Errorf("request %d did not report the fake model's %s input", i+1, expected.Name)
			}
			status, ok := resultStatusFor(summary, *req.ID)
			if !ok {
				return fmt.Errorf("request %d lacks a unique result", i+1)
			}
			if delegated && (*req.ID != expected.ID || status != "succeeded" || hasRefusalFor(summary, *req.ID)) {
				return errors.New("missing successful delegated probe request")
			}
			i++
		}
	}
	if len(issued) != i {
		return fmt.Errorf("fake model issued %d requests, expected %d", len(issued), i)
	}
	return nil
}

func stageProbeWorkspace(workspace *os.Root) error {
	files := map[string]string{
		"check.txt":                           probeText,
		delegatedFile:                         probeText,
		"check.ipynb":                         probeNotebook,
		".claude/skills/check-skill/SKILL.md": probeSkillContent,
		".claude/agents/verifier.md":          "---\nname: verifier\ndescription: Verify the fixture\ntools: Read\n---\nRead check.txt.\n",
	}
	for name, content := range files {
		if err := workspace.MkdirAll(filepath.Dir(name), 0o700); err != nil {
			return err
		}
		if err := workspace.WriteFile(name, []byte(content), 0o600); err != nil {
			return err
		}
	}
	return nil
}
