package fakemodel

import (
	"bufio"
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

var Hosts = []string{"api.anthropic.com", "platform.claude.com", "console.anthropic.com", "claude.ai", "claude.com", "api.openai.com", "auth.openai.com", "chatgpt.com"}

type Reply struct {
	Text         string
	Model        string
	InputTokens  int
	OutputTokens int
}

type Config struct {
	Reply        Reply
	RefreshDelay time.Duration
	RefuseModel  bool
	CutOff       bool
	OncePerTurn  bool
	NestedMarker string
	Command      string
	Turns        [][]ToolRequest
	Log          io.Writer
}

type Service struct {
	cfg        Config
	listener   net.Listener
	done       chan error
	tls        *tls.Config
	CAPEM      []byte
	issuedTurn map[int]bool
	msgSeq     int

	*signIn
	logMu  sync.Mutex
	logErr error
}

type signIn struct {
	mu               sync.Mutex
	generation       int
	openAIGeneration int
}

func Start(cfg Config) (*Service, error) {
	leaf, caPEM, err := certificates()
	if err != nil {
		return nil, err
	}
	return listen(cfg, &signIn{generation: 1, openAIGeneration: 1}, caPEM, &tls.Config{Certificates: []tls.Certificate{leaf}, MinVersion: tls.VersionTLS12, NextProtos: []string{"http/1.1"}})
}

func (s *Service) Peer(log io.Writer) (*Service, error) {
	cfg := s.cfg
	cfg.Log = log
	return listen(cfg, s.signIn, s.CAPEM, s.tls)
}

func listen(cfg Config, auth *signIn, caPEM []byte, config *tls.Config) (*Service, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s := &Service{cfg: cfg, listener: l, done: make(chan error, 1), CAPEM: caPEM, signIn: auth, tls: config, issuedTurn: map[int]bool{}}
	go func() { s.done <- s.serve() }()
	return s, nil
}

func (s *Service) ProxyURL() string { return "http://" + s.listener.Addr().String() }

func (s *Service) Close() error {
	err := s.listener.Close()
	s.logMu.Lock()
	defer s.logMu.Unlock()
	return errors.Join(err, s.logErr)
}

func (s *Service) Done() <-chan error { return s.done }

func (s *Service) AccessToken() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return accessToken(s.generation)
}

func (s *Service) RefreshToken() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return refreshToken(s.generation)
}

func accessToken(n int) string  { return fmt.Sprintf("sk-ant-oat01-fake-access-%d", n) }
func refreshToken(n int) string { return fmt.Sprintf("sk-ant-ort01-fake-refresh-%d", n) }

func (s *Service) record(entry map[string]any) bool {
	if s.cfg.Log == nil {
		return true
	}
	entry["time"] = time.Now().UTC().Format(time.RFC3339Nano)
	line, err := json.Marshal(entry)
	s.logMu.Lock()
	defer s.logMu.Unlock()
	if s.logErr != nil {
		return false
	}
	if err == nil {
		var n int
		n, err = s.cfg.Log.Write(append(line, '\n'))
		if err == nil && n != len(line)+1 {
			err = io.ErrShortWrite
		}
	}
	s.logErr = err
	return err == nil
}

var unrecorded = map[string]any{"type": "error", "error": map[string]any{"type": "api_error", "message": "the fake model service can no longer record requests, so it answers none"}}

func (s *Service) serve() error {
	for {
		conn, err := s.listener.Accept()
		if errors.Is(err, net.ErrClosed) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("accept fake model connection: %w", err)
		}
		go s.proxy(conn)
	}
}

func (s *Service) proxy(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	req, err := http.ReadRequest(bufio.NewReader(conn))
	if err != nil {
		return
	}
	host := req.Host
	if req.Method != http.MethodConnect && req.URL != nil {
		host = req.URL.Host
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if req.Method != http.MethodConnect || !slices.Contains(Hosts, host) {
		s.record(map[string]any{"kind": "refused-host", "host": host})
		_, _ = io.WriteString(conn, "HTTP/1.1 502 Refused by the fake model service\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
		return
	}
	if _, err := io.WriteString(conn, "HTTP/1.1 200 Connection established\r\n\r\n"); err != nil {
		return
	}
	tlsConn := tls.Server(conn, s.tls)
	if err := tlsConn.Handshake(); err != nil {
		return
	}
	r := bufio.NewReader(tlsConn)
	for {
		req, err := http.ReadRequest(r)
		if err != nil {
			return
		}
		const maxBody = 64 << 20
		body, readErr := io.ReadAll(io.LimitReader(req.Body, maxBody+1))
		if readErr == nil && len(body) <= maxBody {
			_ = req.Body.Close()
		}
		reqHost := req.Host
		if h, _, err := net.SplitHostPort(reqHost); err == nil {
			reqHost = h
		}
		var status int
		var contentType string
		var out []byte
		closeConn := readErr != nil || len(body) > maxBody
		if closeConn {
			message := "could not read request body"
			statusCode := http.StatusBadRequest
			if len(body) > maxBody {
				message = "request body exceeds 64 MiB"
				statusCode = http.StatusRequestEntityTooLarge
			}
			if !s.record(map[string]any{"kind": "invalid-request", "host": reqHost, "method": req.Method, "path": req.URL.Path, "error": message}) {
				status, contentType, out = jsonReply(http.StatusInternalServerError, unrecorded)
			} else {
				status, contentType, out = jsonReply(statusCode, map[string]any{"type": "error", "error": map[string]any{"type": "invalid_request_error", "message": message}})
			}
		} else if reqHost != host {
			s.record(map[string]any{"kind": "refused-host", "host": reqHost, "tunnel": host})
			status, contentType, out = jsonReply(http.StatusMisdirectedRequest, map[string]any{"type": "error", "error": map[string]any{"type": "not_found_error", "message": "this tunnel answers only for " + host}})
		} else {
			status, contentType, out = s.handle(host, req, body)
		}
		if s.cfg.CutOff && status == http.StatusOK && (req.URL.Path == "/v1/messages" || strings.HasSuffix(req.URL.Path, "/responses")) {
			if _, err := fmt.Fprintf(tlsConn, "HTTP/1.1 200 OK\r\nContent-Type: %s\r\nContent-Length: %d\r\n\r\n", contentType, len(out)); err != nil {
				return
			}
			if _, err := tlsConn.Write(out[:len(out)/2]); err == nil {
				s.record(map[string]any{"kind": "cut-off"})
			}
			return
		}
		resp := &http.Response{
			StatusCode: status, ProtoMajor: 1, ProtoMinor: 1, Request: req,
			Header:        http.Header{"Content-Type": {contentType}, "Content-Length": {strconv.Itoa(len(out))}},
			Body:          io.NopCloser(bytes.NewReader(out)),
			ContentLength: int64(len(out)), Close: closeConn,
		}
		if err := resp.Write(tlsConn); err != nil || closeConn {
			return
		}
	}
}

func (s *Service) handle(host string, r *http.Request, body []byte) (int, string, []byte) {
	if host == "chatgpt.com" || host == "auth.openai.com" && codexRefresh(body) {
		return s.handleOpenAI(host, r, body)
	}
	switch {
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/oauth/token"):
		mediaType, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";")
		return s.refresh(host, body, strings.EqualFold(strings.TrimSpace(mediaType), "application/x-www-form-urlencoded"))
	case host == "api.openai.com" && r.Method == http.MethodPost && r.URL.Path == "/v1/responses" && len(s.cfg.Turns) > 0:
		return s.responses(host, r, body)
	case r.Method == http.MethodPost && (r.URL.Path == "/v1/messages" || host == "api.openai.com" && r.URL.Path == "/v1/responses"):
		return s.messages(host, r, body)
	default:
		s.record(map[string]any{"kind": "other", "host": host, "method": r.Method, "path": r.URL.Path})
		return jsonReply(http.StatusNotFound, map[string]any{"type": "error", "error": map[string]any{"type": "not_found_error", "message": "not served by the fake model service"}})
	}
}

func (s *Service) refresh(host string, body []byte, formEncoded bool) (int, string, []byte) {
	started := time.Now().UTC()
	invalid := func() (int, string, []byte) {
		if !s.record(map[string]any{"kind": "refresh", "accepted": false, "started": started.Format(time.RFC3339Nano), "error": "invalid_request"}) {
			return jsonReply(http.StatusInternalServerError, unrecorded)
		}
		return jsonReply(http.StatusBadRequest, map[string]string{"error": "invalid_request"})
	}
	var given string
	if formEncoded {
		form, err := url.ParseQuery(string(body))
		if err != nil || len(form["refresh_token"]) != 1 {
			return invalid()
		}
		given = form.Get("refresh_token")
	} else {
		var req struct {
			RefreshToken string `json:"refresh_token"`
		}
		if err := strictjson.DecodeOpen(body, &req); err != nil || req.RefreshToken == "" {
			return invalid()
		}
		given = req.RefreshToken
	}
	time.Sleep(s.cfg.RefreshDelay)
	s.mu.Lock()
	ok := given == refreshToken(s.generation)
	if ok {
		s.generation++
	}
	n := s.generation
	s.mu.Unlock()
	if !s.record(map[string]any{"kind": "refresh", "accepted": ok, "started": started.Format(time.RFC3339Nano)}) {
		return jsonReply(http.StatusInternalServerError, unrecorded)
	}
	if !ok {
		return jsonReply(http.StatusBadRequest, map[string]any{"error": "invalid_grant", "error_description": "Refresh token already used or unknown"})
	}
	scope := "user:inference user:profile user:sessions:claude_code user:mcp_servers user:file_upload"
	if host == "auth.openai.com" {
		scope = "openid offline_access resource.invoke chatgpt.tokens.use.direct"
	}
	return jsonReply(http.StatusOK, map[string]any{
		"access_token": accessToken(n), "refresh_token": refreshToken(n), "expires_in": 28800, "token_type": "Bearer",
		"scope": scope,
	})
}

func (s *Service) messages(host string, r *http.Request, body []byte) (int, string, []byte) {
	s.mu.Lock()
	authorized := r.Header.Get("Authorization") == "Bearer "+accessToken(s.generation)
	refreshed := s.generation > 1
	s.mu.Unlock()
	req := &struct {
		Model  *string `json:"model"`
		Stream *bool   `json:"stream"`
	}{Stream: new(bool)}
	decodeErr := json.Unmarshal(body, &req)
	entry := map[string]any{"kind": "model", "host": host, "authorized": authorized, "refreshed": refreshed}
	if json.Valid(body) {
		entry["body"] = json.RawMessage(body)
	}
	if !s.record(entry) {
		return jsonReply(http.StatusInternalServerError, unrecorded)
	}
	if decodeErr != nil || req == nil || req.Model == nil || req.Stream == nil {
		return jsonReply(http.StatusBadRequest, map[string]any{"type": "error", "error": map[string]any{"type": "invalid_request_error", "message": "request body must be a valid JSON object with valid model and stream fields"}})
	}
	if !authorized || s.cfg.RefuseModel {
		return jsonReply(http.StatusUnauthorized, map[string]any{"type": "error", "error": map[string]any{"type": "authentication_error", "message": "invalid or expired token"}})
	}
	reply := s.cfg.Reply
	model := reply.Model
	if model == "" {
		model = *req.Model
	}
	usage := map[string]any{"input_tokens": reply.InputTokens, "output_tokens": reply.OutputTokens}
	if r.URL.Path == "/v1/responses" {
		return responses(reply, model, usage)
	}
	var scripted messagesRequest
	if err := json.Unmarshal(body, &scripted); err != nil {
		return jsonReply(http.StatusBadRequest, map[string]string{"error": "invalid messages or tools"})
	}
	var id string
	var requests []ToolRequest
	if s.cfg.OncePerTurn {
		answered, _ := scripted.results()
		if s.cfg.NestedMarker != "" {
			hasAgent, hasRead := false, false
			for _, tool := range scripted.Tools {
				if tool.Name == "Agent" {
					hasAgent = true
				}
				if tool.Name == "Read" {
					hasRead = true
				}
			}
			switch {
			case hasRead && !hasAgent && bytes.Contains(body, []byte(s.cfg.NestedMarker)):
				answered = 1
			case answered != 0 || !hasAgent:
				answered = len(s.cfg.Turns)
			}
		}
		s.mu.Lock()
		seq := s.msgSeq
		s.msgSeq++
		if len(scripted.Tools) > 0 && answered < len(s.cfg.Turns) && !s.issuedTurn[answered] {
			s.issuedTurn[answered] = true
			requests = s.cfg.Turns[answered]
		}
		s.mu.Unlock()
		id = "msg_fake_" + strconv.Itoa(seq)
	} else {
		id, requests = turns{requests: s.cfg.Turns}.next(scripted)
	}
	if len(requests) > 0 && !s.record(map[string]any{"kind": "tools", "issued": requests}) {
		return jsonReply(http.StatusInternalServerError, unrecorded)
	}
	if !*req.Stream {
		stop := "end_turn"
		content := []any{map[string]any{"type": "text", "text": reply.Text}}
		if len(requests) > 0 {
			stop = "tool_use"
			content = nil
			for _, tool := range requests {
				content = append(content, map[string]any{"type": "tool_use", "id": tool.ID, "name": tool.Name, "input": tool.Input})
			}
		}
		return jsonReply(http.StatusOK, map[string]any{
			"id": id, "type": "message", "role": "assistant", "model": model,
			"content":     content,
			"stop_reason": stop, "stop_sequence": nil, "usage": usage,
		})
	}
	return eventStream(messageEvents(id, model, usage, reply.Text, requests))
}

func responses(reply Reply, model string, usage map[string]any) (int, string, []byte) {
	usage["total_tokens"] = reply.InputTokens + reply.OutputTokens
	usage["input_tokens_details"] = map[string]int{"cached_tokens": 0}
	usage["output_tokens_details"] = map[string]int{"reasoning_tokens": 0}
	part := func(text string) map[string]any {
		return map[string]any{"type": "output_text", "text": text, "annotations": []any{}}
	}
	item := func(status string, content []any) map[string]any {
		return map[string]any{"type": "message", "id": "msg_1", "role": "assistant", "status": status, "content": content}
	}
	end := item("completed", []any{part(reply.Text)})
	events := []map[string]any{
		{"type": "response.created", "response": map[string]any{"id": "resp_fake", "model": model, "status": "in_progress"}},
		{"type": "response.output_item.added", "output_index": 0, "item": item("in_progress", []any{})},
		{"type": "response.content_part.added", "output_index": 0, "content_index": 0, "item_id": "msg_1", "part": part("")},
		{"type": "response.output_text.delta", "output_index": 0, "content_index": 0, "item_id": "msg_1", "delta": reply.Text},
		{"type": "response.output_item.done", "output_index": 0, "item": end},
		{"type": "response.completed", "response": map[string]any{"id": "resp_fake", "model": model, "status": "completed", "output": []any{end}, "usage": usage}},
	}
	for i, event := range events {
		event["sequence_number"] = i
	}
	return eventStream(events)
}

func eventStream(events []map[string]any) (int, string, []byte) {
	var b bytes.Buffer
	for _, e := range events {
		data, _ := json.Marshal(e)
		fmt.Fprintf(&b, "event: %s\ndata: %s\n\n", e["type"], data)
	}
	return http.StatusOK, "text/event-stream", b.Bytes()
}

func jsonReply(status int, v any) (int, string, []byte) {
	data, _ := json.Marshal(v)
	return status, "application/json", data
}

func certificates() (tls.Certificate, []byte, error) {
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	now := time.Now()
	caTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "EvalSpan fake model service (throwaway)"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(48 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	ca, err := x509.ParseCertificate(caDER)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	leafTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "fake provider"}, DNSNames: Hosts,
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(47 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTemplate, ca, &leafKey.PublicKey, caKey)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})
	return tls.Certificate{Certificate: [][]byte{leafDER, caDER}, PrivateKey: leafKey}, caPEM, nil
}
