package egressproxy_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/egressproxy"
)

func TestEgressProxy_AllowlistBlockAndNone(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("TARGET_OK"))
	}))
	defer target.Close()

	u, _ := url.Parse(target.URL)
	targetPort, _ := strconv.Atoi(u.Port())

	// 1. Allowlist allows target host+port, denies other hosts and daemon ports 7421/7422.
	p, err := egressproxy.New("127.0.0.1:0", func(host string, port int) error {
		if (host == "127.0.0.1" || host == "localhost") && (port == 7421 || port == 7422) {
			return fmt.Errorf("N1: blocked daemon port %d", port)
		}
		if host == "127.0.0.1" && port == targetPort {
			return nil
		}
		return fmt.Errorf("R2: host %s:%d denied", host, port)
	})
	if err != nil {
		t.Fatalf("New proxy: %v", err)
	}
	defer func() { _ = p.Close() }()

	proxyURL, _ := url.Parse(p.URL())
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}}

	// Allowed request -> 200
	resp, err := client.Get(target.URL)
	if err != nil {
		t.Fatalf("allowed GET failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for allowed host, got %d", resp.StatusCode)
	}

	// Disallowed host -> 403 with X-Faktri-Egress: blocked
	resp2, err := client.Get("http://blocked.invalid/")
	if err != nil {
		t.Fatalf("blocked GET transport error: %v", err)
	}
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusForbidden || resp2.Header.Get("X-Faktri-Egress") != "blocked" {
		t.Fatalf("expected 403 blocked for disallowed host, got %d (%q)", resp2.StatusCode, resp2.Header.Get("X-Faktri-Egress"))
	}

	// Daemon port 7421 -> 403
	resp3, err := client.Get("http://127.0.0.1:7421/api/v1/auth/me")
	if err != nil {
		t.Fatalf("daemon port GET transport error: %v", err)
	}
	_ = resp3.Body.Close()
	if resp3.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for daemon port 7421, got %d", resp3.StatusCode)
	}

	if p.AllowedCount() != 1 || p.DeniedCount() != 2 {
		t.Fatalf("expected allowed=1 denied=2, got allowed=%d denied=%d", p.AllowedCount(), p.DeniedCount())
	}

	// 2. Network=none blocks everything via CONNECT and HTTP.
	pNone, err := egressproxy.New("127.0.0.1:0", func(host string, port int) error {
		return fmt.Errorf("R2: network=none (%s:%d)", host, port)
	})
	if err != nil {
		t.Fatalf("New none proxy: %v", err)
	}
	defer func() { _ = pNone.Close() }()
	noneURL, _ := url.Parse(pNone.URL())
	noneClient := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(noneURL)}}
	resp4, err := noneClient.Get(target.URL)
	if err != nil {
		t.Fatalf("none GET transport error: %v", err)
	}
	_ = resp4.Body.Close()
	if resp4.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for network=none, got %d", resp4.StatusCode)
	}
	// HTTPS CONNECT to denied host should fail with 403.
	_, err = noneClient.Get("https://example.com/")
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "forbidden") {
		t.Fatalf("expected HTTPS CONNECT forbidden error under network=none, got %v", err)
	}
}
