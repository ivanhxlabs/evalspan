package cli

import (
	"encoding/json"
	"fmt"
	"io"
)

const JSONVersion = 1

const (
	exitOK       = 0
	exitInvalid  = 2
	exitRefused  = 5
	exitInternal = 6
)

type Error struct {
	Exit           int
	Code           string
	Message        string
	Details        map[string]any
	NextAction     string
	terminalAction string
}

func (e *Error) Error() string { return e.Message }

func invalid(code, format string, args ...any) *Error {
	return &Error{Exit: exitInvalid, Code: code, Message: fmt.Sprintf(format, args...)}
}

func internal(code, format string, args ...any) *Error {
	return &Error{Exit: exitInternal, Code: code, Message: fmt.Sprintf(format, args...)}
}

type output struct {
	json   bool
	stdout io.Writer
	stderr io.Writer
}

type PageInfo struct {
	Limit      int    `json:"limit"`
	Returned   int    `json:"returned"`
	Total      int    `json:"total"`
	NextCursor string `json:"nextCursor,omitempty"`
}

type envelope struct {
	Version  int        `json:"version"`
	Action   *string    `json:"action"`
	OK       bool       `json:"ok"`
	Data     any        `json:"data,omitempty"`
	Error    *errorBody `json:"error,omitempty"`
	Page     *PageInfo  `json:"page,omitempty"`
	Warnings []string   `json:"warnings,omitempty"`
}

type errorBody struct {
	Code       string         `json:"code"`
	Message    string         `json:"message"`
	Details    map[string]any `json:"details,omitempty"`
	NextAction string         `json:"nextAction,omitempty"`
}

func (o output) success(action string, data any, text string) int {
	return o.successWith(action, data, nil, nil, text)
}

func (o output) successWith(action string, data any, page *PageInfo, warnings []string, text string) int {
	if o.json {
		return o.writeJSON(envelope{Version: JSONVersion, Action: &action, OK: true, Data: data, Page: page, Warnings: warnings})
	}
	if _, err := io.WriteString(o.stdout, text); err != nil {
		return exitInternal
	}
	return exitOK
}

func (o output) failure(action string, e *Error) int {
	if o.json {
		var a *string
		if action != "" {
			a = &action
		}
		if code := o.writeJSON(envelope{Version: JSONVersion, Action: a, OK: false, Error: &errorBody{
			Code: e.Code, Message: e.Message, Details: e.Details, NextAction: e.NextAction,
		}}); code != exitOK {
			return code
		}
		return e.Exit
	}
	o.diagnosticf("evalspan: %s\n", terminalText(e.Message))
	if e.terminalAction != "" {
		o.diagnosticf("%s\n", e.terminalAction)
	} else if e.NextAction != "" {
		o.diagnosticf("%s\n", terminalText(e.NextAction))
	}
	return e.Exit
}

func (o output) diagnosticf(format string, args ...any) {
	fmt.Fprintf(o.stderr, format, args...) //nolint:errcheck // Best effort: a diagnostic failure must not mask the original error.
}

func (o output) writeJSON(v envelope) int {
	data, err := json.Marshal(v)
	if err != nil {
		o.diagnosticf("evalspan: can't write JSON output: %v\n", err)
		return exitInternal
	}
	if _, err := o.stdout.Write(append(data, '\n')); err != nil {
		return exitInternal
	}
	return exitOK
}
