package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/ivanhxlabs/evalspan/internal/fakemodel"
)

func main() {
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT)
	os.Exit(run(os.Args[1:], stop, os.Stdout, os.Stderr))
}

func run(args []string, stop <-chan os.Signal, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("fake-model", flag.ContinueOnError)
	flags.SetOutput(stderr)
	text := flags.String("reply", "Done.", "text of every model reply")
	model := flags.String("reply-model", "", "model every reply reports; the requested model when empty")
	inputTokens := flags.Int("input-tokens", 11, "input tokens every reply reports")
	outputTokens := flags.Int("output-tokens", 5, "output tokens every reply reports")
	refreshDelay := flags.Duration("refresh-delay", 0, "how long a sign-in refresh takes")
	refuseModel := flags.Bool("refuse-model-calls", false, "answer every model call as unauthorized")
	command := flags.String("command", "", "shell command Codex CLI is asked to run once before it answers")
	codexAuth := flags.String("codex-auth", "", "file to write a Codex CLI sign-in for this service to")
	codexExpired := flags.Bool("codex-expired", false, "make the Codex CLI sign-in's access token expired")
	toolCalls := flags.String("tool-calls", "", "JSON file of turns, each a list of {id, name, input} tool requests Claude Code is asked to make before it answers")
	logPath := flags.String("log", "", "file that records every request, one JSON object per line")
	caPath := flags.String("ca", "", "file to write the throwaway certificate authority to (required)")
	readyPath := flags.String("ready", "", "file to write the ready line to, as well as stdout")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *caPath == "" || flags.NArg() != 0 {
		fmt.Fprintln(stderr, "usage: fake-model --ca FILE [--ready FILE] [--log FILE] [--reply TEXT] [--reply-model MODEL] [--refresh-delay DURATION] [--codex-auth FILE]") //nolint:errcheck // Best effort: usage goes to stderr.
		return 2
	}
	cfg := fakemodel.Config{
		Reply:        fakemodel.Reply{Text: *text, Model: *model, InputTokens: *inputTokens, OutputTokens: *outputTokens},
		RefreshDelay: *refreshDelay,
		RefuseModel:  *refuseModel,
		Command:      *command,
	}
	if *toolCalls != "" {
		data, err := os.ReadFile(*toolCalls)
		if err == nil {
			err = json.Unmarshal(data, &cfg.Turns)
		}
		if err != nil {
			fmt.Fprintln(stderr, "fake-model: --tool-calls:", err) //nolint:errcheck // Best effort: diagnostics go to stderr.
			return 2
		}
	}
	if *logPath != "" {
		f, err := os.OpenFile(*logPath, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
		if err != nil {
			fmt.Fprintln(stderr, "fake-model:", err) //nolint:errcheck // Best effort: diagnostics go to stderr.
			return 1
		}
		defer func() { _ = f.Close() }()
		cfg.Log = f
	}
	svc, err := fakemodel.Start(cfg)
	if err != nil {
		fmt.Fprintln(stderr, "fake-model:", err) //nolint:errcheck // Best effort: diagnostics go to stderr.
		return 1
	}
	defer func() { _ = svc.Close() }()
	if err := os.WriteFile(*caPath, svc.CAPEM, 0o600); err != nil {
		fmt.Fprintln(stderr, "fake-model:", err) //nolint:errcheck // Best effort: diagnostics go to stderr.
		return 1
	}
	if *codexAuth != "" {
		auth, _ := json.Marshal(svc.CodexAuth(*codexExpired))
		if err := os.WriteFile(*codexAuth, auth, 0o600); err != nil {
			fmt.Fprintln(stderr, "fake-model:", err) //nolint:errcheck // Best effort: diagnostics go to stderr.
			return 1
		}
	}
	ready, _ := json.Marshal(map[string]any{
		"proxy": svc.ProxyURL(), "ca": *caPath, "hosts": fakemodel.Hosts,
		"accessToken": svc.AccessToken(), "refreshToken": svc.RefreshToken(),
	})
	if *readyPath != "" {
		if err := os.WriteFile(*readyPath, append(ready, '\n'), 0o600); err != nil {
			fmt.Fprintln(stderr, "fake-model:", err) //nolint:errcheck // Best effort: diagnostics go to stderr.
			return 1
		}
	}
	if _, err := fmt.Fprintf(stdout, "%s\n", ready); err != nil {
		return 1
	}
	select {
	case <-stop:
	case err := <-svc.Done():
		if err != nil {
			_, _ = fmt.Fprintln(stderr, "fake-model:", err)
			return 1
		}
	}
	return 0
}
