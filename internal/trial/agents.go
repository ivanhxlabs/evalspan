package trial

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/ivanhxlabs/evalspan/internal/fileio"
	"github.com/ivanhxlabs/evalspan/internal/plan"
)

const DefaultAgentsSubdir = "a/agents"

type StagedAgent struct {
	Name            string   `json:"name"`
	FrontmatterName string   `json:"frontmatterName,omitempty"`
	Path            string   `json:"path"`
	Allow           []string `json:"allow"`
	SHA256          string   `json:"sha256"`
}

func stagedAgentFilename(name string) string {
	return name + ".md"
}

func (f *Folders) StageAgents(agents []plan.Agent) ([]StagedAgent, error) {
	if len(agents) == 0 {
		return nil, nil
	}
	if err := f.verify(); err != nil {
		return nil, err
	}
	if err := f.root.MkdirAll(DefaultAgentsSubdir, 0o700); err != nil {
		return nil, fmt.Errorf("create staged agents folder: %w", err)
	}
	baseRoot, err := f.root.OpenRoot(DefaultAgentsSubdir)
	if err != nil {
		return nil, fmt.Errorf("open staged agents folder: %w", err)
	}
	defer func() { _ = baseRoot.Close() }()
	basePath := filepath.Join(f.Root, filepath.FromSlash(DefaultAgentsSubdir))
	if err := fileio.VerifyDirectory(basePath, baseRoot); err != nil {
		return nil, err
	}

	staged := make([]StagedAgent, 0, len(agents))
	for _, ag := range agents {
		src, err := ag.Open()
		if err != nil {
			return nil, fmt.Errorf("stage agent %q: %w", ag.Name, err)
		}
		filename := stagedAgentFilename(ag.Name)
		dst, openErr := baseRoot.OpenFile(filename, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		var copyErr error
		if openErr == nil {
			n, err := io.Copy(dst, io.LimitReader(src, fileio.MaxWorkspaceFileSize+1))
			if err == nil && n > fileio.MaxWorkspaceFileSize {
				err = fmt.Errorf("definition exceeds %d bytes", fileio.MaxWorkspaceFileSize)
			}
			copyErr = errors.Join(err, dst.Close())
		}
		if err := errors.Join(openErr, copyErr, src.Close()); err != nil {
			return nil, fmt.Errorf("stage agent %q: %w", ag.Name, err)
		}
		staged = append(staged, StagedAgent{
			Name:            ag.Name,
			FrontmatterName: ag.FrontmatterName,
			Path:            filepath.Join(basePath, filename),
			Allow:           slices.Clone(ag.Allow),
			SHA256:          ag.SHA256,
		})
	}
	if err := f.VerifyStagedAgents(agents); err != nil {
		return nil, err
	}
	return staged, nil
}

func (f *Folders) VerifyStagedAgents(agents []plan.Agent) error {
	if len(agents) == 0 {
		return nil
	}
	if err := f.verify(); err != nil {
		return err
	}
	aRoot, err := f.root.OpenRoot("a")
	if err != nil {
		return fmt.Errorf("verify staged agents parent: %w", err)
	}
	aPath := filepath.Join(f.Root, "a")
	parentErr := verifyOnlyEntries(aPath, aRoot, []string{"agents"}, "staged agents parent")
	if err := errors.Join(parentErr, aRoot.Close()); err != nil {
		return err
	}
	baseRoot, err := f.root.OpenRoot(DefaultAgentsSubdir)
	if err != nil {
		return fmt.Errorf("verify staged agents: %w", err)
	}
	defer func() { _ = baseRoot.Close() }()
	basePath := filepath.Join(f.Root, filepath.FromSlash(DefaultAgentsSubdir))
	if err := fileio.VerifyDirectory(basePath, baseRoot); err != nil {
		return err
	}
	info, err := baseRoot.Stat(".")
	if err != nil {
		return err
	}
	if info.Mode() != fs.ModeDir|0o700 {
		return errors.New("staged agents folder must have mode 0700")
	}
	entries, err := fs.ReadDir(baseRoot.FS(), ".")
	if err != nil {
		return fmt.Errorf("read staged agents folder: %w", err)
	}
	expectedFiles := make([]string, 0, len(agents))
	for _, ag := range agents {
		expectedFiles = append(expectedFiles, stagedAgentFilename(ag.Name))
	}
	gotFiles := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.Type().IsRegular() {
			return fmt.Errorf("staged agents folder holds non-regular entry %q", e.Name())
		}
		gotFiles = append(gotFiles, e.Name())
	}
	slices.Sort(expectedFiles)
	slices.Sort(gotFiles)
	if !slices.Equal(gotFiles, expectedFiles) {
		return fmt.Errorf("staged agents folder entries %v don't match expected %v", gotFiles, expectedFiles)
	}
	for _, ag := range agents {
		if err := verifyOneStagedAgent(baseRoot, ag); err != nil {
			return err
		}
	}
	return nil
}

func verifyOneStagedAgent(baseRoot *os.Root, expected plan.Agent) error {
	filename := stagedAgentFilename(expected.Name)
	file, err := fileio.OpenRegular(baseRoot, filename)
	if err != nil {
		return fmt.Errorf("staged agent %q read-back failed: %w", expected.Name, err)
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return fmt.Errorf("staged agent %q read-back failed: %w", expected.Name, err)
	}
	if info.Mode() != 0o600 {
		return fmt.Errorf("staged agent %q must have mode 0600", expected.Name)
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Nlink != 1 {
		return fmt.Errorf("staged agent %q must have exactly one hard link", expected.Name)
	}
	data, err := io.ReadAll(io.LimitReader(file, fileio.MaxWorkspaceFileSize+1))
	if err != nil {
		return fmt.Errorf("staged agent %q read-back failed: %w", expected.Name, err)
	}
	if len(data) > fileio.MaxWorkspaceFileSize {
		return fmt.Errorf("staged agent %q exceeds %d bytes", expected.Name, fileio.MaxWorkspaceFileSize)
	}
	gotSHA := plan.ComputeAgentFingerprint(data)
	if gotSHA != expected.SHA256 {
		return fmt.Errorf("staged agent %q fingerprint %s doesn't match previewed %s (the definition changed after preview or the staged copy didn't match)", expected.Name, gotSHA, expected.SHA256)
	}
	if expected.PinnedSHA256 != "" && gotSHA != expected.PinnedSHA256 {
		return fmt.Errorf("staged agent %q fingerprint %s doesn't match pinned sha256 %s", expected.Name, gotSHA, expected.PinnedSHA256)
	}
	return nil
}
