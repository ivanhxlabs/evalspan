package cli

import (
	"encoding/json"
	"fmt"
	"io"
)

// JSONVersion is the only version of the JSON output this EvalSpan writes.
const JSONVersion = 1

// Exit codes shared by every command.
const (
	exitOK       = 0
	exitInvalid  = 2
	exitRefused  = 5
	exitInternal = 6
)

// Error is a failure a maintainer or script can act on. Code is stable.
// Message is safe to show: it names what is wrong, such as a path, a setting
// or the field or value an adapter got wrong, and quotes nothing else. It
// never holds an adapter's stderr, other environment values or the contents
// of a file.
type Error struct {
	Exit       int
	Code       string
	Message    string
	Details    map[string]any
	NextAction string
}

func (e *Error) Error() string { return e.Message }

func invalid(code, format string, args ...any) *Error {
	return &Error{Exit: exitInvalid, Code: code, Message: fmt.Sprintf(format, args...)}
}

func internal(code, format string, args ...any) *Error {
	return &Error{Exit: exitInternal, Code: code, Message: fmt.Sprintf(format, args...)}
}

// output writes a command's result as plain text or versioned JSON.
type output struct {
	json   bool
	stdout io.Writer
	stderr io.Writer
}

type envelope struct {
	Version int        `json:"version"`
	Action  *string    `json:"action"`
	OK      bool       `json:"ok"`
	Data    any        `json:"data,omitempty"`
	Error   *errorBody `json:"error,omitempty"`
}

type errorBody struct {
	Code       string         `json:"code"`
	Message    string         `json:"message"`
	Details    map[string]any `json:"details,omitempty"`
	NextAction string         `json:"nextAction,omitempty"`
}

// success writes data, or text when the output is plain.
func (o output) success(action string, data any, text string) int {
	if o.json {
		return o.writeJSON(envelope{Version: JSONVersion, Action: &action, OK: true, Data: data})
	}
	if _, err := io.WriteString(o.stdout, text); err != nil {
		return exitInternal
	}
	return exitOK
}

// failure writes an error and returns its exit code. action is empty when
// the command couldn't be identified.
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
	fmt.Fprintf(o.stderr, "evalspan: %s\n", e.Message)
	if e.NextAction != "" {
		fmt.Fprintf(o.stderr, "%s\n", e.NextAction)
	}
	return e.Exit
}

func (o output) writeJSON(v envelope) int {
	data, err := json.Marshal(v)
	if err != nil {
		fmt.Fprintf(o.stderr, "evalspan: can't write JSON output: %v\n", err)
		return exitInternal
	}
	if _, err := o.stdout.Write(append(data, '\n')); err != nil {
		return exitInternal
	}
	return exitOK
}
