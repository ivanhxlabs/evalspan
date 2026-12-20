package codexcli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"
)

const maxTelemetryBatch = 64 << 20

type receiver struct {
	listener net.Listener
	server   *http.Server
	save     func(name string) io.Writer
	done     chan error
	handlers sync.WaitGroup

	mu      sync.Mutex
	batches int
	records []record
	err     error
}

type record map[string]string

func startReceiver(save func(name string) io.Writer) (*receiver, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("can't listen for Codex CLI telemetry: %w", err)
	}
	r := &receiver{listener: l, save: save, done: make(chan error, 1)}
	r.server = &http.Server{Handler: r, ReadHeaderTimeout: 10 * time.Second}
	go func() { r.done <- r.server.Serve(l) }()
	return r, nil
}

func (r *receiver) endpoint() string { return "http://" + r.listener.Addr().String() + "/v1/logs" }

func (r *receiver) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	r.handlers.Add(1)
	defer r.handlers.Done()
	if req.Method != http.MethodPost || req.URL.Path != "/v1/logs" {
		http.NotFound(w, req)
		return
	}
	body, err := io.ReadAll(io.LimitReader(req.Body, maxTelemetryBatch+1))
	r.mu.Lock()
	defer r.mu.Unlock()
	switch {
	case err != nil:
		r.err = errors.Join(r.err, fmt.Errorf("reading a telemetry batch: %w", err))
	case len(body) > maxTelemetryBatch:
		r.err = errors.Join(r.err, fmt.Errorf("a telemetry batch was larger than %d bytes", maxTelemetryBatch))
	default:
		records, decodeErr := decodeBatch(body)
		if decodeErr != nil {
			r.err = errors.Join(r.err, decodeErr)
		}
		r.records = append(r.records, records...)
		r.batches++
		if _, err := r.save(fmt.Sprintf("telemetry-%04d.json", r.batches)).Write(body); err != nil {
			r.err = errors.Join(r.err, fmt.Errorf("saving telemetry: %w", err))
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, "{}")
}

func (r *receiver) stop() ([]record, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	closeErr := r.server.Shutdown(ctx)
	if err := <-r.done; err != nil && !errors.Is(err, http.ErrServerClosed) {
		closeErr = errors.Join(closeErr, err)
	}
	r.handlers.Wait()
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.records, errors.Join(r.err, closeErr)
}

type anyValue struct {
	StringValue *string          `json:"stringValue"`
	BoolValue   *bool            `json:"boolValue"`
	IntValue    *json.RawMessage `json:"intValue"`
	DoubleValue *float64         `json:"doubleValue"`
}

func (v anyValue) text() string {
	switch {
	case v.StringValue != nil:
		return *v.StringValue
	case v.BoolValue != nil:
		return strconv.FormatBool(*v.BoolValue)
	case v.IntValue != nil:
		var s string
		if json.Unmarshal(*v.IntValue, &s) == nil {
			return s
		}
		return string(*v.IntValue)
	case v.DoubleValue != nil:
		return strconv.FormatFloat(*v.DoubleValue, 'g', -1, 64)
	}
	return ""
}

func decodeBatch(body []byte) ([]record, error) {
	var batch struct {
		ResourceLogs []struct {
			ScopeLogs []struct {
				LogRecords []struct {
					Attributes []struct {
						Key   string   `json:"key"`
						Value anyValue `json:"value"`
					} `json:"attributes"`
				} `json:"logRecords"`
			} `json:"scopeLogs"`
		} `json:"resourceLogs"`
	}
	if err := json.Unmarshal(body, &batch); err != nil {
		return nil, fmt.Errorf("a telemetry batch isn't OTLP JSON: %w", err)
	}
	var out []record
	for _, rl := range batch.ResourceLogs {
		for _, sl := range rl.ScopeLogs {
			for _, lr := range sl.LogRecords {
				rec := record{}
				for _, a := range lr.Attributes {
					rec[a.Key] = a.Value.text()
				}
				out = append(out, rec)
			}
		}
	}
	return out, nil
}
