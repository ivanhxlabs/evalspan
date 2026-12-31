package batch

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/fileio"
	"github.com/ivanhxlabs/evalspan/internal/home"
	"github.com/ivanhxlabs/evalspan/internal/trial"
)

type savedCommandRecord struct {
	Check           string   `json:"check"`
	ExitCode        *int     `json:"exitCode"`
	TimedOut        bool     `json:"timedOut"`
	LaunchError     string   `json:"launchError"`
	Tampered        []string `json:"tampered"`
	OverlaySHA256   string   `json:"overlaySha256"`
	StdoutTruncated bool     `json:"stdoutTruncated"`
	StderrTruncated bool     `json:"stderrTruncated"`
}

func commandEvidenceKey(checkName string) string {
	sum := sha256.Sum256([]byte(checkName))
	return hex.EncodeToString(sum[:8])
}

func saveCommandEvidence(attempt *home.Folder, checkName string, run trial.CommandRun) (err error) {
	root, err := attempt.Sub("commands", home.CreateOrOpen)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	sub, err := root.Sub(commandEvidenceKey(checkName), home.CreateNew)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, sub.Close()) }()
	tampered := run.Evidence.Tampered
	if tampered == nil {
		tampered = []string{}
	}
	rec := savedCommandRecord{
		Check:           checkName,
		ExitCode:        run.Evidence.ExitCode,
		TimedOut:        run.Evidence.TimedOut,
		LaunchError:     run.Evidence.LaunchError,
		Tampered:        tampered,
		OverlaySHA256:   run.Evidence.OverlaySHA256,
		StdoutTruncated: run.Evidence.StdoutTruncated,
		StderrTruncated: run.Evidence.StderrTruncated,
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	if err := sub.WriteFile("result.json", append(data, '\n')); err != nil {
		return err
	}
	if err := sub.WriteFile("stdout", run.Stdout); err != nil {
		return err
	}
	return sub.WriteFile("stderr", run.Stderr)
}

func saveChangedFile(attempt *home.Folder, src io.Reader, path string) (tooLarge bool, err error) {
	dir, err := attempt.Sub("changed-files", home.CreateOrOpen)
	if err != nil {
		return false, err
	}
	defer func() { err = errors.Join(err, dir.Close()) }()
	for {
		part, rest, nested := strings.Cut(path, "/")
		if !nested {
			break
		}
		child, err := dir.Sub(part, home.CreateOrOpen)
		if err != nil {
			return false, err
		}
		parent := dir
		dir, path = child, rest
		if err := parent.Close(); err != nil {
			return false, err
		}
	}
	out, err := dir.CreateFile(path)
	if err != nil {
		return false, err
	}
	n, err := io.Copy(out, io.LimitReader(src, fileio.MaxWorkspaceFileSize+1))
	err = errors.Join(err, out.Close())
	tooLarge = n > fileio.MaxWorkspaceFileSize
	if err != nil || tooLarge {
		err = errors.Join(err, dir.RemoveFile(path))
	}
	return tooLarge, err
}
