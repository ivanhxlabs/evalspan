package cli

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/ivanhxlabs/evalspan/internal/adapter"
	"github.com/ivanhxlabs/evalspan/internal/home"
)

var adapterCommands = map[string]func(commandContext) int{
	"list":     adapterList,
	"register": adapterRegister,
	"remove":   adapterRemove,
}

// adapterEntry is one adapter in JSON output: its registration and either
// what its describe reported or why that failed.
type adapterEntry struct {
	adapter.Registration
	Describe *adapter.Description `json:"describe,omitempty"`
	Error    *errorBody           `json:"error,omitempty"`
}

func adapterRegister(c commandContext) int {
	if len(c.args) != 1 || len(c.passthrough) == 0 {
		return c.fail(usageError("invalid_arguments", "usage: evalspan adapter register NAME PROGRAM [ARG...]"))
	}
	name := c.args[0]
	if e := checkName(name); e != nil {
		return c.fail(e)
	}
	// JSON can't hold these bytes, so the saved registration would differ
	// from the program and arguments describe checked.
	for _, arg := range c.passthrough {
		if !utf8.ValidString(arg) {
			return c.fail(usageError("invalid_arguments", "the program and its arguments must be valid UTF-8, and %q isn't", arg))
		}
	}
	h, folder, e := openHome(c.env)
	if e != nil {
		return c.fail(e)
	}
	if folder != nil {
		defer func() { _ = folder.Close() }()
	}
	regs, err := adapter.Load(folder)
	if err != nil {
		return c.fail(registryError(err))
	}
	if _, ok := adapter.Find(regs, name); ok {
		return c.fail(alreadyRegistered(name))
	}
	program, err := adapter.ResolveProgram(c.passthrough[0], c.env.Getenv)
	if err != nil {
		return c.fail(invalid("adapter_program_not_found", "%v", err))
	}
	if !utf8.ValidString(program) {
		return c.fail(invalid("invalid_arguments", "the program's path must be valid UTF-8, and %q isn't", program))
	}
	reg := adapter.Registration{Name: name, Program: program, Args: append([]string{}, c.passthrough[1:]...)}

	desc, err := adapter.Describe(reg, nil, c.env.Getenv, c.env.Stderr)
	if err != nil {
		e := describeError(err)
		e.Message += ", so it wasn't registered"
		return c.fail(e)
	}
	if folder == nil {
		if folder, err = h.Create(); err != nil {
			return c.fail(homeError(h, err))
		}
		defer func() { _ = folder.Close() }()
	}
	if err := adapter.Add(folder, reg); err != nil {
		if errors.Is(err, adapter.ErrAlreadyRegistered) {
			return c.fail(alreadyRegistered(name))
		}
		return c.fail(registryError(err))
	}
	entry := adapterEntry{Registration: reg, Describe: &desc}
	return c.out.success(c.action, entry, fmt.Sprintf("Registered adapter %s.\n\n%s", name, formatEntry(entry)))
}

func adapterList(c commandContext) int {
	if len(c.args) != 0 || len(c.passthrough) != 0 {
		return c.fail(usageError("invalid_arguments", "usage: evalspan adapter list"))
	}
	_, folder, e := openHome(c.env)
	if e != nil {
		return c.fail(e)
	}
	if folder != nil {
		defer func() { _ = folder.Close() }()
	}
	regs, err := adapter.Load(folder)
	if err != nil {
		return c.fail(registryError(err))
	}
	entries := []adapterEntry{}
	for _, reg := range regs {
		entry := adapterEntry{Registration: reg}
		desc, err := adapter.Describe(reg, folder, c.env.Getenv, c.env.Stderr)
		if errors.Is(err, adapter.ErrNotRegistered) {
			continue // Removed or replaced since the list was read.
		}
		if err != nil {
			var de *adapter.DescribeError
			if !errors.As(err, &de) {
				return c.fail(registryError(err))
			}
			e := describeError(err)
			entry.Error = &errorBody{Code: e.Code, Message: e.Message}
		} else {
			entry.Describe = &desc
		}
		entries = append(entries, entry)
	}
	var text strings.Builder
	if len(entries) == 0 {
		text.WriteString("No adapters are registered.\n")
	}
	for i, entry := range entries {
		if i > 0 {
			text.WriteString("\n")
		}
		text.WriteString(formatEntry(entry))
	}
	return c.out.success(c.action, map[string]any{"adapters": entries}, text.String())
}

func adapterRemove(c commandContext) int {
	if len(c.args) != 1 || len(c.passthrough) != 0 {
		return c.fail(usageError("invalid_arguments", "usage: evalspan adapter remove NAME"))
	}
	name := c.args[0]
	if adapter.IsBuiltIn(name) {
		return c.fail(invalid("adapter_name_reserved", "%q is a built-in adapter and can't be removed", name))
	}
	_, folder, e := openHome(c.env)
	if e != nil {
		return c.fail(e)
	}
	if folder != nil {
		defer func() { _ = folder.Close() }()
	}
	removed, err := adapter.Remove(folder, name)
	if errors.Is(err, adapter.ErrNotRegistered) {
		return c.fail(notRegistered(name))
	}
	if err != nil {
		return c.fail(registryError(err))
	}
	entry := adapterEntry{Registration: removed}
	return c.out.success(c.action, entry, fmt.Sprintf("Removed adapter %s.\n", name))
}

func checkName(name string) *Error {
	if adapter.IsBuiltIn(name) {
		e := invalid("adapter_name_reserved", "%q is the name of a built-in adapter", name)
		e.NextAction = "Choose another name."
		return e
	}
	if !adapter.ValidName(name) {
		return invalid("invalid_adapter_name", "adapter name %q must be lowercase letters, digits and hyphens, start with a letter and be at most 64 characters", name)
	}
	return nil
}

func alreadyRegistered(name string) *Error {
	return &Error{
		Exit:       exitRefused,
		Code:       "adapter_already_registered",
		Message:    fmt.Sprintf("an adapter named %q is already registered", name),
		NextAction: fmt.Sprintf("Remove it first with: evalspan adapter remove %s", name),
	}
}

func notRegistered(name string) *Error {
	e := invalid("adapter_not_registered", "no adapter named %q is registered", name)
	e.NextAction = "Run evalspan adapter list to see the registered adapters."
	return e
}

func describeError(err error) *Error {
	var de *adapter.DescribeError
	if !errors.As(err, &de) {
		return internal("internal_error", "describe failed: %v", err)
	}
	switch de.Kind {
	case adapter.ContractUnsupported:
		return invalid("adapter_contract_unsupported", "%s", de.Message)
	case adapter.DescribeInvalid:
		return invalid("adapter_describe_invalid", "%s", de.Message)
	default:
		return invalid("adapter_describe_failed", "%s", de.Message)
	}
}

// openHome finds EvalSpan's folder and opens it, checked. The folder is nil
// when it doesn't exist yet.
func openHome(env Env) (home.Home, *home.Folder, *Error) {
	h, err := home.Resolve(env.Getenv)
	if err != nil {
		var inRepo *home.InRepositoryError
		var relative *home.RelativeError
		switch {
		case errors.As(err, &inRepo):
			e := invalid("home_in_repository", "%v", err)
			e.NextAction = fmt.Sprintf("Set %s to a folder outside any Git repository.", home.EnvVar)
			return home.Home{}, nil, e
		case errors.As(err, &relative):
			return home.Home{}, nil, invalid("invalid_home", "%v", err)
		default:
			return home.Home{}, nil, internal("home_unavailable", "%v", err)
		}
	}
	folder, err := h.Open()
	if err != nil {
		return home.Home{}, nil, homeError(h, err)
	}
	return h, folder, nil
}

// homeError reports a folder EvalSpan can't use.
func homeError(h home.Home, err error) *Error {
	var unsafe *home.UnsafeError
	if errors.As(err, &unsafe) {
		return unsafeHome(unsafe)
	}
	return internal("home_unavailable", "can't use EvalSpan's folder %s: %v", h.Dir, rootCause(err))
}

func unsafeHome(u *home.UnsafeError) *Error {
	e := invalid("home_writable_by_others", "%v", u)
	e.NextAction = fmt.Sprintf("If it's yours, run: chmod go-w %s\nOtherwise set %s to a folder only you can write.", shellQuote(u.Path), home.EnvVar)
	return e
}

func registryError(err error) *Error {
	var unsafe *home.UnsafeError
	if errors.As(err, &unsafe) {
		return unsafeHome(unsafe)
	}
	return internal("registrations_unreadable", "%v", err)
}

// shellQuote quotes a path for a command the maintainer can paste.
func shellQuote(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\n'\"\\$`*?[]{}()<>|&;#~!") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// rootCause returns the innermost error in a chain, dropping the operation
// and path that the message already names.
func rootCause(err error) error {
	for {
		next := errors.Unwrap(err)
		if next == nil {
			return err
		}
		err = next
	}
}

// formatEntry shows an adapter as plain text.
func formatEntry(e adapterEntry) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n", e.Name)
	fmt.Fprintf(&b, "  program: %s\n", strings.Join(append([]string{e.Program}, quoteAll(e.Args)...), " "))
	if e.Error != nil {
		fmt.Fprintf(&b, "  describe failed: %s\n", e.Error.Message)
		return b.String()
	}
	d := e.Describe
	fmt.Fprintf(&b, "  adapter: %s %s\n", d.Adapter.Name, d.Adapter.Version)
	fmt.Fprintf(&b, "  harness: %s %s\n", d.Harness.Name, d.Harness.Version)
	versions := make([]string, len(*d.ContractVersions))
	for i, v := range *d.ContractVersions {
		versions[i] = strconv.Itoa(v)
	}
	fmt.Fprintf(&b, "  contract versions: %s\n", strings.Join(versions, ", "))
	fmt.Fprintf(&b, "  capabilities: %s\n", orNone(*d.Capabilities))
	settings := make([]string, len(*d.Settings))
	for i, s := range *d.Settings {
		settings[i] = s.Name
		if len(s.Values) > 0 {
			settings[i] += " (" + strings.Join(s.Values, ", ") + ")"
		}
	}
	fmt.Fprintf(&b, "  settings: %s\n", orNone(settings))
	fmt.Fprintf(&b, "  short model names: %s\n", orNone(*d.ShortModelNames))
	return b.String()
}

func orNone(items []string) string {
	if len(items) == 0 {
		return "none"
	}
	return strings.Join(items, ", ")
}

func quoteAll(args []string) []string {
	out := make([]string, len(args))
	for i, a := range args {
		if a == "" || strings.ContainsAny(a, " \t\n'\"\\$`") {
			out[i] = strconv.Quote(a)
		} else {
			out[i] = a
		}
	}
	return out
}
