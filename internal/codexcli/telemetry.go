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
	if r.err == nil || errors.Is(err, errAttributeConflict) {
		r.err = err
	}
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
	var batch struct {
		ResourceLogs []struct {
			ScopeLogs []struct {
				LogRecords []struct {
					Attributes []struct {
						Key   string `json:"key"`
						Value *struct {
							String *string `json:"stringValue"`
						} `json:"value"`
					} `json:"attributes"`
				} `json:"logRecords"`
			} `json:"scopeLogs"`
		} `json:"resourceLogs"`
	}
	if err := strictjson.DecodeOpen(body, &batch); err != nil {
		return nil, nil, fmt.Errorf("a telemetry batch isn't OTLP JSON: %w", err)
	}
	if batch.ResourceLogs == nil {
		return nil, nil, errors.New("an OTLP batch has no resourceLogs array")
	}
	var starts []startRecord
	var invocations []skillInvocationRecord
	for _, rl := range batch.ResourceLogs {
		if rl.ScopeLogs == nil {
			return nil, nil, errors.New("OTLP resource logs have no scopeLogs array")
		}
		for _, sl := range rl.ScopeLogs {
			if sl.LogRecords == nil {
				return nil, nil, errors.New("OTLP scope logs have no logRecords array")
			}
			for _, lr := range sl.LogRecords {
				if lr.Attributes == nil {
					return nil, nil, errors.New("an OTLP log record has no attributes array")
				}
				fields := map[string]string{}
				for _, a := range lr.Attributes {
					if a.Key == "" || a.Value == nil {
						return nil, nil, errors.New("an OTLP attribute lacks a key or value")
					}
					switch a.Key {
					case "event.name", "conversation.id", "model", "reasoning_effort", "skill.name", "skill.invocation_type":
						if a.Value.String == nil {
							return nil, nil, fmt.Errorf("the Codex CLI attribute %s isn't a string", a.Key)
						}
						if old, ok := fields[a.Key]; ok && old != *a.Value.String {
							return nil, nil, fmt.Errorf("%w: %s", errAttributeConflict, a.Key)
						}
						fields[a.Key] = *a.Value.String
					}
				}
				switch fields["event.name"] {
				case "codex.conversation_starts":
					starts = append(starts, startRecord{thread: fields["conversation.id"], model: fields["model"], effort: fields["reasoning_effort"]})
				case "codex.skill_invocation":
					if strings.TrimSpace(fields["skill.name"]) == "" {
						return nil, nil, errors.New("a Codex CLI skill_invocation event is missing skill.name")
					}
					invocations = append(invocations, skillInvocationRecord{
						thread:         fields["conversation.id"],
						name:           fields["skill.name"],
						invocationType: fields["skill.invocation_type"],
					})
				}
			}
		}
	}
	return starts, invocations, nil
}
