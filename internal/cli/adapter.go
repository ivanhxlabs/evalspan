package cli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/ivanhxlabs/evalspan/internal/adapter"
	"github.com/ivanhxlabs/evalspan/internal/claudecode"
	"github.com/ivanhxlabs/evalspan/internal/codexcli"
	"github.com/ivanhxlabs/evalspan/internal/compat"
	"github.com/ivanhxlabs/evalspan/internal/harness"
	"github.com/ivanhxlabs/evalspan/internal/home"
	"github.com/ivanhxlabs/evalspan/internal/pi"
)

var adapterCommands = map[string]func(commandContext) int{
	"list":     adapterList,
	"register": adapterRegister,
	"remove":   adapterRemove,
	"check":    adapterCheck,
}

type adapterEntry struct {
	adapter.Registration
	BuiltIn  bool                 `json:"builtIn"`
	Describe *adapter.Description `json:"describe,omitempty"`
	Error    *errorBody           `json:"error,omitempty"`
}

var builtIns = []harness.Spec{claudecode.Spec, pi.Spec, codexcli.Spec}

func builtIn(name string) (harness.Spec, bool) {
	for _, spec := range builtIns {
		if spec.Name == name {
			return spec, true
		}
	}
	return harness.Spec{}, false
}

func builtInEntry(spec harness.Spec, getenv func(string) string) adapterEntry {
	entry := adapterEntry{Registration: adapter.Registration{Name: spec.Name, Args: []string{}}, BuiltIn: true}
	installed, err := spec.Find(getenv)
	if err != nil {
		var p *harness.Problem
		e := internal("harness_unavailable", "%v", err)
		if errors.As(err, &p) {
			e = invalid(p.Code, "%s", p.Message)
		}
		entry.Error = &errorBody{Code: e.Code, Message: e.Message}
		return entry
	}
	entry.Program = installed.Program
	versions := []int{adapter.ContractVersion}
	capabilities := []string{"answer"}
	efforts := slices.Clone(spec.Efforts)
	settings := []adapter.Setting{{Name: "effort", Values: &efforts}}
	shortNames := slices.Clone(spec.ShortModelNames)
	entry.Describe = &adapter.Description{
		Adapter:          adapter.Version{Name: spec.Name, Version: spec.AdapterVersion},
		Harness:          adapter.Version{Name: spec.Label, Version: installed.Version},
		ContractVersions: &versions,
		Capabilities:     &capabilities,
		Settings:         &settings,
		ShortModelNames:  &shortNames,
	}
	return entry
}

func adapterRegister(c commandContext) int {
	if len(c.args) != 1 || len(c.passthrough) == 0 {
		return c.fail(usageError("invalid_arguments", "usage: evalspan adapter register NAME PROGRAM [ARG...]"))
	}
	name := c.args[0]
	if e := checkName(name); e != nil {
		return c.fail(e)
	}
	for _, arg := range c.passthrough {
		if !utf8.ValidString(arg) {
			return c.fail(usageError("invalid_arguments", "the program and its arguments must be valid UTF-8, and %q isn't", arg))
		}
	}
	h, folder, err := home.Open(c.env.Getenv)
	if err != nil {
		return c.fail(homeError(err))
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
			return c.fail(homeError(err))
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
	_, folder, err := home.Open(c.env.Getenv)
	if err != nil {
		return c.fail(homeError(err))
	}
	if folder != nil {
		defer func() { _ = folder.Close() }()
	}
	regs, err := adapter.Load(folder)
	if err != nil {
		return c.fail(registryError(err))
	}
	entries := make([]adapterEntry, 0, len(builtIns)+len(regs))
	for _, spec := range builtIns {
		entries = append(entries, builtInEntry(spec, c.env.Getenv))
	}
	for _, reg := range regs {
		entry := adapterEntry{Registration: reg}
		desc, err := adapter.Describe(reg, folder, c.env.Getenv, c.env.Stderr)
		if errors.Is(err, adapter.ErrNotRegistered) {
			continue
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
	for i, entry := range entries {
		if i > 0 {
			text.WriteString("\n")
		}
		text.WriteString(formatEntry(entry))
	}
	if len(regs) == 0 {
		text.WriteString("\nNo adapters are registered.\n")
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
	_, folder, err := home.Open(c.env.Getenv)
	if err != nil {
		return c.fail(homeError(err))
	}
	if folder != nil {
		defer func() { _ = folder.Close() }()
	}
	var compatErr error
	removed, err := adapter.RemoveWith(folder, name, func() error {
		compatErr = compat.RemoveUnlocked(folder, name)
		return compatErr
	})
	if compatErr != nil {
		return c.fail(compatSaveError(compatErr))
	}
	if errors.Is(err, adapter.ErrNotRegistered) {
		return c.fail(notRegistered(name))
	}
	if err != nil {
		return c.fail(registryError(err))
	}
	entry := adapterEntry{Registration: removed}
	return c.out.success(c.action, entry, fmt.Sprintf("Removed adapter %s.\n", name))
}

func adapterCheck(c commandContext) int {
	if len(c.args) != 1 || len(c.passthrough) != 0 {
		return c.fail(usageError("invalid_arguments", "usage: evalspan adapter check NAME"))
	}
	name := c.args[0]
	h, folder, err := home.Open(c.env.Getenv)
	if err != nil {
		return c.fail(homeError(err))
	}
	defer func() {
		if folder != nil {
			_ = folder.Close()
		}
	}()
	ctx, stop := trialContext()
	defer stop()

	var rec compat.Record
	var extReg *adapter.Registration
	if spec, ok := builtIn(name); ok {
		installed, err := spec.Find(c.env.Getenv)
		if err != nil {
			var p *harness.Problem
			if errors.As(err, &p) {
				return c.fail(invalid(p.Code, "%s", p.Message))
			}
			return c.fail(internal("harness_unavailable", "%v", err))
		}
		if _, err := compat.Load(folder); err != nil {
			return c.fail(compatSaveError(err))
		}
		rec, err = compat.RunBuiltIn(ctx, installed, c.env.Getenv)
		if err != nil {
			return c.fail(compatRunError(err))
		}
	} else {
		regs, err := adapter.Load(folder)
		if err != nil {
			return c.fail(registryError(err))
		}
		reg, ok := adapter.Find(regs, name)
		if !ok {
			return c.fail(notRegistered(name))
		}
		desc, err := adapter.Describe(reg, folder, c.env.Getenv, c.env.Stderr)
		if err != nil {
			if errors.Is(err, adapter.ErrNotRegistered) {
				return c.fail(notRegistered(name))
			}
			var de *adapter.DescribeError
			if !errors.As(err, &de) {
				return c.fail(registryError(err))
			}
			return c.fail(describeError(err))
		}
		if _, err := compat.Load(folder); err != nil {
			return c.fail(compatSaveError(err))
		}
		rec, err = compat.RunExternal(ctx, reg, desc, folder, c.env.Getenv)
		if err != nil {
			return c.fail(compatRunError(err))
		}
		extReg = &reg
	}

	if folder == nil {
		if folder, err = h.Create(); err != nil {
			return c.fail(homeError(err))
		}
	}
	var saveErr error
	if extReg != nil {
		saveErr = compat.SaveRegistered(folder, *extReg, rec)
	} else {
		saveErr = compat.Save(folder, rec)
	}
	if saveErr != nil {
		if errors.Is(saveErr, adapter.ErrNotRegistered) {
			return c.fail(compatRunError(saveErr))
		}
		return c.fail(compatSaveError(saveErr))
	}
	if code := c.out.success(c.action, rec, formatCheck(rec)); code != exitOK {
		return code
	}
	if !rec.Passed {
		return 1
	}
	return exitOK
}

func compatError(err error) *Error {
	return compatStoreError("compat_checks_unreadable", err)
}

func compatSaveError(err error) *Error {
	return compatStoreError("compat_checks_unwritable", err)
}

func compatStoreError(code string, err error) *Error {
	var unsafe *home.UnsafeError
	if errors.As(err, &unsafe) {
		return unsafeHome(unsafe)
	}
	return internal(code, "%v", err)
}

func compatRunError(err error) *Error {
	if errors.Is(err, adapter.ErrNotRegistered) {
		return invalid("adapter_not_registered", "the adapter was removed or changed while checking it")
	}
	if errors.Is(err, context.Canceled) {
		return internal("check_interrupted", "compatibility check interrupted: %v", err)
	}
	return compatStoreError("compat_check_failed", fmt.Errorf("compatibility check failed: %w", err))
}

func formatCheck(rec compat.Record) string {
	var b strings.Builder
	status := "FAILED"
	if rec.Passed {
		status = "PASSED"
	}
	fmt.Fprintf(&b, "Compatibility check for %s (%s %s, %s %s, %s): %s\n\n",
		terminalText(rec.Name),
		terminalText(rec.Adapter.Name), terminalText(rec.Adapter.Version),
		terminalText(rec.Harness.Name), terminalText(rec.Harness.Version),
		terminalText(rec.System.String()), status)
	for _, s := range rec.Scenarios {
		label := "FAIL"
		switch s.Status {
		case compat.StatusPassed:
			label = "PASS"
		case compat.StatusNotRequired:
			label = "N/A "
		}
		fmt.Fprintf(&b, "  %s  %s: %s\n", label, terminalText(s.ID), terminalText(s.Reason))
	}
	fmt.Fprintf(&b, "\nSummary: %d passed, %d failed, %d not required (%d scenarios)\n",
		rec.Counts.Passed, rec.Counts.Failed, rec.Counts.NotRequired, rec.Counts.Total)
	return b.String()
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

func homeError(err error) *Error {
	var inRepo *home.InRepositoryError
	var relative *home.RelativeError
	var unsafe *home.UnsafeError
	switch {
	case errors.As(err, &inRepo):
		e := invalid("home_in_repository", "%v", err)
		e.NextAction = fmt.Sprintf("Set %s to a folder outside any Git repository.", home.EnvVar)
		return e
	case errors.As(err, &relative):
		return invalid("invalid_home", "%v", err)
	case errors.As(err, &unsafe):
		return unsafeHome(unsafe)
	default:
		return internal("home_unavailable", "%v", err)
	}
}

func unsafeHome(u *home.UnsafeError) *Error {
	e := invalid("home_writable_by_others", "%v", u)
	e.NextAction = fmt.Sprintf(`If it's yours, run: chmod go-w %s
Otherwise set %s to a folder only you can write.
Someone may already have changed the registrations. Before running another adapter command, inspect adapters.json or restore it from a trusted source.`, shellQuote(u.Path), home.EnvVar)
	return e
}

func registryError(err error) *Error {
	var unsafe *home.UnsafeError
	if errors.As(err, &unsafe) {
		return unsafeHome(unsafe)
	}
	return internal("registrations_unreadable", "%v", err)
}

func shellQuote(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\n'\"\\$`*?[]{}()<>|&;#~!") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func formatEntry(e adapterEntry) string {
	var b strings.Builder
	if e.BuiltIn {
		fmt.Fprintf(&b, "%s (built-in)\n", e.Name)
		if e.Error != nil {
			fmt.Fprintf(&b, "  unavailable: %s\n", terminalText(e.Error.Message))
			return b.String()
		}
		fmt.Fprintf(&b, "  harness program: %s\n", terminalText(e.Program))
	} else {
		fmt.Fprintf(&b, "%s\n", e.Name)
		fmt.Fprintf(&b, "  program: %s\n", strings.Join(append([]string{e.Program}, quoteAll(e.Args)...), " "))
	}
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
		if s.Values == nil {
			continue
		}
		if len(*s.Values) == 0 {
			settings[i] += " (no values accepted)"
		} else {
			settings[i] += " (" + strings.Join(*s.Values, ", ") + ")"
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
