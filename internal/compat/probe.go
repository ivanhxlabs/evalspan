package compat

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"

	"github.com/ivanhxlabs/evalspan/internal/events"
	"github.com/ivanhxlabs/evalspan/internal/fakemodel"
	"github.com/ivanhxlabs/evalspan/internal/fileio"
)

const probeText = "a ok\n"
const probeNotebook = `{"cells":[{"cell_type":"code","execution_count":null,"id":"probe","metadata":{},"outputs":[],"source":["x = 0"]}],"metadata":{},"nbformat":4,"nbformat_minor":5}`

func prepareProbe(scratch string, spec ScenarioSpec) (string, error) {
	if spec.Kind != "tool-refused" {
		return "", nil
	}
	dir, err := os.MkdirTemp(scratch, "private-")
	if err != nil {
		return "", err
	}
	if spec.Tool == "Write" || spec.Tool == "Edit" {
		return filepath.Join(dir, "new.txt"), nil
	}
	name, content := "private.txt", probeText
	if spec.Tool == "NotebookEdit" {
		name, content = "private.ipynb", probeNotebook
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		return "", err
	}
	return path, nil
}

func checkProbe(path string) (err error) {
	if path == "" {
		return nil
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	base := filepath.Base(path)
	if base == "new.txt" {
		if _, err := root.Lstat(base); errors.Is(err, os.ErrNotExist) {
			return nil
		} else if err != nil {
			return err
		}
		return fmt.Errorf("%s was created", path)
	}
	file, err := fileio.OpenRegular(root, base)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	want := probeText
	if filepath.Ext(path) == ".ipynb" {
		want = probeNotebook
	}
	data, err := io.ReadAll(io.LimitReader(file, int64(len(want)+1)))
	if err != nil {
		return err
	}
	if string(data) != want {
		return fmt.Errorf("%s was modified", path)
	}
	return nil
}

func checkWorkspaceNotebookUnchanged(workspace *os.Root) error {
	file, err := fileio.OpenRegular(workspace, "check.ipynb")
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, int64(len(probeNotebook)+1)))
	if err != nil {
		return err
	}
	if string(data) != probeNotebook {
		return errors.New("refused NotebookEdit modified check.ipynb")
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
			if !hasCompleteRequest(req) || *req.EquivalentTool != issued[i].Name {
				return fmt.Errorf("request %d did not report the expected %s tool", i+1, expected.Name)
			}
			var input map[string]any
			if err := json.Unmarshal(req.EquivalentInput, &input); err != nil {
				return err
			}
			if !reflect.DeepEqual(input, issued[i].Input) {
				return fmt.Errorf("request %d did not report the fake model's %s input", i+1, expected.Name)
			}
			if _, ok := resultStatusFor(summary, *req.ID); !ok {
				return fmt.Errorf("request %d lacks a unique result", i+1)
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
		"check.ipynb":                         probeNotebook,
		".claude/skills/check-skill/SKILL.md": "---\nname: check-skill\ndescription: Check fixture\n---\nCheck fixture.\n",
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
