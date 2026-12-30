package e2e

import (
	"bufio"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func throughFakeService(t *testing.T, f *fakeService, connectTo, host string) int {
	t.Helper()
	conn, err := net.Dial("tcp", strings.TrimPrefix(f.proxy, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := fmt.Fprintf(conn, "CONNECT %s:443 HTTP/1.1\r\nHost: %s:443\r\n\r\n", connectTo, connectTo); err != nil {
		t.Fatal(err)
	}
	r := bufio.NewReader(conn)
	resp, err := http.ReadResponse(r, nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode
	}
	pem, err := os.ReadFile(f.ca)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(pem)
	tlsConn := tls.Client(conn, &tls.Config{RootCAs: pool, ServerName: connectTo, MinVersion: tls.VersionTLS12})
	req, _ := http.NewRequest(http.MethodPost, "https://"+host+"/v1/messages", strings.NewReader(`{"model":"m"}`))
	req.Header.Set("Authorization", "Bearer "+f.accessToken)
	if err := req.Write(tlsConn); err != nil {
		t.Fatal(err)
	}
	resp, err = http.ReadResponse(bufio.NewReader(tlsConn), req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func TestTheFakeServiceRejectsInvalidAndOversizedRequests(t *testing.T) {
	t.Parallel()
	f := startFakeService(t, t.TempDir())
	pem, err := os.ReadFile(f.ca)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		t.Fatal("invalid fake CA")
	}
	proxy, err := url.Parse(f.proxy)
	if err != nil {
		t.Fatal(err)
	}
	transport := &http.Transport{Proxy: http.ProxyURL(proxy), TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport}
	post := func(path, mediaType string, body io.Reader, want int) {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, "https://api.anthropic.com"+path, body)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+f.accessToken)
		req.Header.Set("Content-Type", mediaType)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil || resp.StatusCode != want {
			t.Fatalf("%s: status %d, body %s, read error %v; want %d", path, resp.StatusCode, data, err, want)
		}
		if want != http.StatusOK && !strings.Contains(string(data), "error") {
			t.Fatalf("missing error response: %s", data)
		}
	}
	if entries := f.entries(); len(entries) != 0 {
		t.Fatalf("expected an empty request log, got %d entries", len(entries))
	}
	post("/oauth/token", "application/json", strings.NewReader(`{"refresh_token":"MARK-secret"`), http.StatusBadRequest)
	post("/oauth/token", "application/x-www-form-urlencoded", strings.NewReader(`refresh_token=MARK-secret%`), http.StatusBadRequest)
	for _, body := range []string{`{`, `null`, `[]`, `{}`, `{"stream":false}`, `{"model":123}`, `{"model":null}`, `{"stream":"yes"}`, `{"stream":null}`, `{} {}`} {
		post("/v1/messages", "application/json", strings.NewReader(body), http.StatusBadRequest)
	}
	const limit = 64 << 20
	prefix := `{"model":"m"}`
	post("/v1/messages", "application/json", io.MultiReader(strings.NewReader(prefix), io.LimitReader(spaceReader{}, int64(limit-len(prefix)))), http.StatusOK)
	post("/v1/messages", "application/json", io.MultiReader(strings.NewReader(prefix), io.LimitReader(spaceReader{}, int64(limit+1-len(prefix)))), http.StatusRequestEntityTooLarge)
	post("/oauth/token", "application/json", strings.NewReader(`{"refresh_token":"`+f.refreshToken+`"}`), http.StatusOK)
	if f.count("refresh", false) != 2 || f.count("refresh", true) != 1 {
		t.Fatal("expected two rejected refresh attempts and a successful refresh")
	}
	if data, err := os.ReadFile(f.log); err != nil || strings.Contains(string(data), "MARK-secret") || strings.Contains(string(data), f.refreshToken) {
		t.Fatalf("missing or unredacted request log: %v", err)
	}
}

type spaceReader struct{}

func (spaceReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = ' '
	}
	return len(p), nil
}

func TestTheFakeServiceAnswersOnlyForTheProvidersHosts(t *testing.T) {
	t.Parallel()
	f := startFakeService(t, t.TempDir())
	if got := throughFakeService(t, f, "api.anthropic.com", "api.anthropic.com"); got != http.StatusOK {
		t.Errorf("control: the provider's own host got %d", got)
	}
	if got := throughFakeService(t, f, "example.com", "example.com"); got == http.StatusOK {
		t.Error("a tunnel to another host was opened")
	}
	if got := throughFakeService(t, f, "api.anthropic.com", "example.com"); got == http.StatusOK {
		t.Error("a request for another host inside the provider's tunnel was answered")
	}
}

func TestFakeServiceResponsesReportsReplyModelWithToolCalls(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	turns := filepath.Join(dir, "turns.json")
	if err := os.WriteFile(turns, []byte(`[[{"id":"call_1","name":"bash","input":{"command":"echo hi"}}]]`), 0o600); err != nil {
		t.Fatal(err)
	}
	postResponses := func(f *fakeService, body string) (int, string) {
		t.Helper()
		pem, err := os.ReadFile(f.ca)
		if err != nil {
			t.Fatal(err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			t.Fatal("invalid fake CA")
		}
		proxy, err := url.Parse(f.proxy)
		if err != nil {
			t.Fatal(err)
		}
		transport := &http.Transport{Proxy: http.ProxyURL(proxy), TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}
		defer transport.CloseIdleConnections()
		client := &http.Client{Transport: transport}
		req, err := http.NewRequest(http.MethodPost, "https://api.openai.com/v1/responses", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+f.accessToken)
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, string(data)
	}
	validBody := `{"model":"gpt-6.2-sol","input":[{"role":"developer","content":"sys"}],"tools":[{"type":"function","name":"bash"}]}`
	overridden := startFakeService(t, t.TempDir(), "--reply", "Port Amsel", "--reply-model", "gpt-wrong-9.9", "--tool-calls", turns)
	if status, body := postResponses(overridden, validBody); status != http.StatusOK || !strings.Contains(body, `"model":"gpt-wrong-9.9"`) || strings.Contains(body, `"model":"gpt-6.2-sol"`) {
		t.Fatalf("overridden model: status %d, body %.300s", status, body)
	}
	for _, invalid := range []string{
		`{"model":"gpt-6.2-sol","input":[{"type":"","role":"user","content":"hi"}],"tools":[{"type":"function","name":"bash"}]}`,
		`{"model":"gpt-6.2-sol","input":[{"type":null,"role":"user","content":"hi"}],"tools":[{"type":"function","name":"bash"}]}`,
		`{"model":"gpt-6.2-sol","input":[{"role":"user","content":{}}],"tools":[{"type":"function","name":"bash"}]}`,
	} {
		if status, body := postResponses(overridden, invalid); status != http.StatusBadRequest {
			t.Errorf("invalid input %s: status %d, body %.200s; want 400", invalid, status, body)
		}
	}
	requested := startFakeService(t, t.TempDir(), "--reply", "Port Amsel", "--tool-calls", turns)
	if status, body := postResponses(requested, validBody); status != http.StatusOK || !strings.Contains(body, `"model":"gpt-6.2-sol"`) || strings.Contains(body, `"model":"gpt-wrong-9.9"`) {
		t.Fatalf("control requested model: status %d, body %.300s", status, body)
	}
}
