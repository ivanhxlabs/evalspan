package codexcli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ivanhxlabs/evalspan/internal/capture"
	"github.com/ivanhxlabs/evalspan/internal/fileio"
	"github.com/ivanhxlabs/evalspan/internal/harness"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

const maxTelemetryBatch = 64 << 20
const MaxExtraFileBytes = 128 << 20

var errAttributeConflict = errors.New("conflicting Codex CLI telemetry attributes")

type receiver struct {
	listener net.Listener
	server   *http.Server
	save     func(name string, src io.Reader) error
	done     chan error

	mu          sync.Mutex
	stopped     bool
	batches     int
	starts      []startRecord
	invocations []skillInvocationRecord
	retained    int
	err         error
}

type startRecord struct {
	thread, model, effort string
}

type skillInvocationRecord struct {
	thread, name, invocationType string
}

func startReceiver(save func(name string, src io.Reader) error) (*receiver, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("can't listen for Codex CLI telemetry: %w", err)
	}
	r := &receiver{listener: l, save: save, done: make(chan error, 1)}
	r.server = &http.Server{Handler: r, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second}
	go func() { r.done <- r.server.Serve(l) }()
	return r, nil
}

func (r *receiver) endpoint() string { return "http://" + r.listener.Addr().String() + "/v1/logs" }

func (r *receiver) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost || req.URL.Path != "/v1/logs" {
		http.NotFound(w, req)
		return
	}
	r.mu.Lock()
	if r.stopped {
		r.mu.Unlock()
		http.Error(w, "receiver closed", http.StatusServiceUnavailable)
		return
	}
	status, err := r.receive(req.Body)
	r.mu.Unlock()
	if err != nil {
		http.Error(w, http.StatusText(status), status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, "{}")
}

func readExtras(paths []string) (func(harness.Stream) error, error) {
	slices.SortFunc(paths, func(a, b string) int { return strings.Compare(filepath.Base(a), filepath.Base(b)) })
	var r receiver
	var previous string
	for _, path := range paths {
		name := filepath.Base(path)
		if !ValidTelemetryName(name) {
			return nil, fmt.Errorf("invalid Codex CLI extra file %q", name)
		}
		if name == previous {
			return nil, fmt.Errorf("duplicate extra file name %q", name)
		}
		previous = name
		f, err := fileio.OpenRegularPath(path)
		if err != nil {
			return nil, fmt.Errorf("open extra %s: %w", path, err)
		}
		info, err := f.Stat()
		if err != nil {
			return nil, errors.Join(err, f.Close())
		}
		if info.Size() > MaxExtraFileBytes {
			return nil, errors.Join(fmt.Errorf("extra %s exceeds %d bytes", path, MaxExtraFileBytes), f.Close())
		}
		status, readErr := r.receive(io.LimitReader(f, maxTelemetryBatch+1))
		closeErr := f.Close()
		if status == http.StatusInternalServerError || closeErr != nil {
			return nil, fmt.Errorf("read extra %s: %w", path, errors.Join(readErr, closeErr))
		}
	}
	return func(stream harness.Stream) error {
		tr, ok := stream.(*translator)
		if !ok {
			return errors.New("unexpected Codex CLI stream")
		}
		tr.telemetry, tr.invocations, tr.telemetryErr = r.starts, r.invocations, r.err
		return nil
	}, nil
}

func (r *receiver) receive(src io.Reader) (int, error) {
	status, err := r.ingest(src)
	r.err = telemetryProblem(r.err, err)
	return status, err
}

func (r *receiver) ingest(src io.Reader) (int, error) {
	r.batches++
	body := &capture.Buffer{Limit: maxTelemetryBatch}
	if r.save != nil {
		if err := r.save(fmt.Sprintf("telemetry-%04d.json", r.batches), io.TeeReader(src, body)); err != nil {
			return http.StatusInternalServerError, fmt.Errorf("receiving telemetry: %w", err)
		}
	} else if _, err := io.Copy(body, src); err != nil {
		return http.StatusInternalServerError, fmt.Errorf("receiving telemetry: %w", err)
	}
	if body.Truncated {
		return http.StatusRequestEntityTooLarge, fmt.Errorf("a telemetry batch was larger than %d bytes", maxTelemetryBatch)
	}
	starts, invocations, err := decodeBatch(body.Bytes())
	if err != nil {
		return http.StatusBadRequest, err
	}
	for _, start := range starts {
		if err := r.retain(len(r.starts), len(start.thread)+len(start.model)+len(start.effort), "start"); err != nil {
			return http.StatusRequestEntityTooLarge, err
		}
		r.starts = append(r.starts, start)
	}
	for _, inv := range invocations {
		if err := r.retain(len(r.invocations), len(inv.thread)+len(inv.name)+len(inv.invocationType), "skill invocation"); err != nil {
			return http.StatusRequestEntityTooLarge, err
		}
		r.invocations = append(r.invocations, inv)
	}
	return http.StatusOK, nil
}

func (r *receiver) retain(count, size int, kind string) error {
	if count >= 65536 || size > maxTelemetryBatch-r.retained {
		return fmt.Errorf("too many Codex CLI %s events to translate", kind)
	}
	r.retained += size
	return nil
}

func (r *receiver) stop() error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	shutdownErr := r.server.Shutdown(ctx)
	var closeErr error
	if shutdownErr != nil {
		closeErr = r.server.Close()
	}
	if err := <-r.done; err != nil && !errors.Is(err, http.ErrServerClosed) {
		closeErr = errors.Join(closeErr, err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stopped = true
	r.err = errors.Join(r.err, shutdownErr)
	return closeErr
}

func decodeBatch(body []byte) ([]startRecord, []skillInvocationRecord, error) {
	var starts []startRecord
	var invocations []skillInvocationRecord
	err := visitTelemetry(body, func(fields map[string]string) {
		switch fields["event.name"] {
		case "codex.conversation_starts":
			starts = append(starts, startRecord{thread: fields["conversation.id"], model: fields["model"], effort: fields["reasoning_effort"]})
		case "codex.skill_invocation":
			invocations = append(invocations, skillInvocationRecord{
				thread:         fields["conversation.id"],
				name:           fields["skill.name"],
				invocationType: fields["skill.invocation_type"],
			})
		}
	})
	return starts, invocations, err
}

func otlpArray(parent any, name string) ([]any, error) {
	obj, _ := parent.(map[string]any)
	values, ok := obj[name].([]any)
	if !ok {
		return nil, fmt.Errorf("an OTLP batch has no %s array", name)
	}
	return values, nil
}

func telemetryProblem(previous, err error) error {
	if previous == nil || errors.Is(err, errAttributeConflict) {
		return err
	}
	return previous
}

func visitTelemetry(body []byte, visit func(map[string]string)) error {
	var batch map[string]any
	if err := strictjson.DecodeOpen(body, &batch); err != nil {
		return fmt.Errorf("a telemetry batch isn't OTLP JSON: %w", err)
	}
	resources, err := otlpArray(batch, "resourceLogs")
	if err != nil {
		return err
	}
	var problem error
	for _, resource := range resources {
		scopes, err := otlpArray(resource, "scopeLogs")
		if err != nil {
			problem = telemetryProblem(problem, err)
			continue
		}
		for _, scope := range scopes {
			records, err := otlpArray(scope, "logRecords")
			if err != nil {
				problem = telemetryProblem(problem, err)
				continue
			}
			for _, record := range records {
				attrs, err := otlpArray(record, "attributes")
				if err != nil {
					problem = telemetryProblem(problem, err)
					continue
				}
				fields, err := telemetryFields(attrs)
				if err != nil {
					problem = telemetryProblem(problem, err)
				}
				visit(fields)
			}
		}
	}
	return problem
}

func telemetryFields(attrs []any) (map[string]string, error) {
	fields := map[string]string{}
	var problem error
	for _, raw := range attrs {
		attr, _ := raw.(map[string]any)
		key, _ := attr["key"].(string)
		value, _ := attr["value"].(map[string]any)
		if key == "" || len(value) != 1 {
			problem = telemetryProblem(problem, errors.New("an OTLP attribute needs a key and one value"))
			continue
		}
		s, ok := value["stringValue"].(string)
		old, exists := fields[key]
		switch key {
		case "event.name", "conversation.id", "model", "reasoning_effort", "skill.name", "skill.invocation_type":
			if exists && old != s {
				problem = telemetryProblem(problem, fmt.Errorf("%w: %s", errAttributeConflict, key))
				continue
			}
		case "call_id", "tool_name", "arguments", "output", "success", "decision", "output_truncated":
			if exists {
				problem = telemetryProblem(problem, fmt.Errorf("duplicate Codex CLI attribute %s", key))
				continue
			}
			if key == "success" || key == "output_truncated" {
				if b, isBool := value["boolValue"].(bool); isBool {
					s, ok = strconv.FormatBool(b), true
				}
				if s != "true" && s != "false" {
					problem = telemetryProblem(problem, fmt.Errorf("invalid Codex CLI %s flag", key))
					continue
				}
			}
		default:
			continue
		}
		if !ok {
			problem = telemetryProblem(problem, fmt.Errorf("the Codex CLI attribute %s isn't a string", key))
			continue
		}
		fields[key] = s
	}
	if problem != nil {
		return fields, problem
	}
	switch fields["event.name"] {
	case "codex.skill_invocation":
		if strings.TrimSpace(fields["skill.name"]) == "" {
			return fields, errors.New("a Codex CLI skill_invocation event is missing skill.name")
		}
	case "":
		return fields, errors.New("a Codex CLI telemetry record is missing event.name")
	case "codex.tool_result", "codex.tool_decision":
		keys := []string{"conversation.id", "tool_name", "call_id"}
		if fields["event.name"] == "codex.tool_result" {
			keys = append(keys, "arguments", "success", "output")
		} else {
			switch fields["decision"] {
			case "approved", "denied", "rejected", "abort":
			default:
				return fields, errors.New("a Codex CLI tool_decision event has no recognized decision")
			}
		}
		for _, key := range keys {
			if value, ok := fields[key]; !ok || (key != "output" && strings.TrimSpace(value) == "") {
				return fields, fmt.Errorf("a Codex CLI %s event is missing %s", fields["event.name"], key)
			}
		}
	}
	return fields, nil
}
