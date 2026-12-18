package e2e

import (
	"bufio"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"net/http"
	"os"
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
