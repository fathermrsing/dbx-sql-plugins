package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestMCPEndpointPolicy(t *testing.T) {
	for _, tc := range []struct {
		raw, want   string
		ip, consent bool
	}{
		{"http://localhost:5225/mcp", "http://127.0.0.1:5225/mcp", false, false},
		{"http://[::1]:5225/mcp", "http://[::1]:5225/mcp", false, false},
		{"http://10.42.0.25:5225/mcp", "http://10.42.0.25:5225/mcp", true, true},
		{"http://172.16.10.15:8080", "http://172.16.10.15:8080/mcp", true, true},
		{"https://172.31.1.15:8443/remote/mcp", "https://172.31.1.15:8443/remote/mcp", true, false},
		{"http://192.168.2.8", "http://192.168.2.8/mcp", true, true},
	} {
		got, err := parseEndpoint(tc.raw)
		if err != nil || got.url != tc.want || got.privateIP != tc.ip {
			t.Fatalf("%q: %+v %v", tc.raw, got, err)
		}
		if (got.checkConsent(false) != nil) != tc.consent || got.checkConsent(true) != nil {
			t.Fatalf("incorrect HTTP consent policy for %q", tc.raw)
		}
	}
	for _, raw := range []string{
		"https://8.8.8.8/mcp", "http://0.0.0.0:5225/mcp", "http://169.254.169.254/mcp",
		"http://100.64.1.2/mcp", "http://172.32.1.1/mcp", "http://localhost.example/mcp",
		"http://dbx.internal/mcp", "http://[fc00::1]/mcp", "http://[::ffff:10.42.0.25]:5225/mcp",
		"http://[10.42.0.25]:5225/mcp", "http://10.42.0.25:0/mcp", "http://10.42.0.25:65536/mcp",
		"http://10.42.0.25:/mcp", "http://10.42.0.25/mcp?", "http://10.42.0.25/mcp#",
		"http://10.42.0.25/mcp?token=s", "http://user@10.42.0.25/mcp",
		"http:10.42.0.25/mcp", "10.42.0.25:5225/mcp", "ftp://10.42.0.25/mcp",
	} {
		if ep, err := parseEndpoint(raw); err == nil {
			t.Errorf("unexpected endpoint for %q: %+v", raw, ep)
		}
	}
}

func TestPrivateHTTPRequiresConsentBeforeTokenLookup(t *testing.T) {
	// vault deliberately absent: policy must reject before accessing credentials.
	e := &Engine{}
	for _, rawOnly := range []bool{false, true} {
		_, err := e.readWithOptions(context.Background(), Target{Endpoint: "http://10.42.0.25:5225/mcp", ConnectionID: "mock"}, "", "ring", 25, ReadOptions{RawOnly: rawOnly})
		if err == nil || !strings.Contains(err.Error(), "允许此地址使用内网 HTTP") {
			t.Fatalf("unexpected policy result: %v", err)
		}
	}
}

func TestPrivateTokenIsolation(t *testing.T) {
	t.Setenv("DBX_DEADLOCK_MCP_TOKEN", "loopback-env")
	e := &Engine{vault: memoryVault{}}
	local, _ := parseEndpoint("http://localhost:5225/mcp")
	lan, _ := parseEndpoint("http://10.42.0.25:5225/mcp")
	tls, _ := parseEndpoint("https://10.42.0.25:5225/mcp")
	other, _ := parseEndpoint("http://10.42.0.25:5226/mcp")
	otherPath, _ := parseEndpoint("http://10.42.0.25:5225/other")
	for _, ep := range []mcpEndpoint{lan, tls, other, otherPath} {
		if tok, _ := e.resolveToken(ep, ""); tok != "" {
			t.Fatal("loopback environment token crossed into a private endpoint")
		}
	}
	if tok, _ := e.resolveToken(local, ""); tok != "loopback-env" {
		t.Fatal("loopback compatibility lost")
	}
	if _, err := e.credential("deadlock/token/save", lan.url, "private-token"); err != nil {
		t.Fatal(err)
	}
	if tok, err := e.resolveToken(lan, ""); err != nil || tok != "private-token" {
		t.Fatal("saved private endpoint token not found", err)
	}
	for _, ep := range []mcpEndpoint{tls, other, otherPath} {
		if tok, _ := e.resolveToken(ep, ""); tok != "" {
			t.Fatal("saved token crossed into another endpoint")
		}
	}
}

// Rewrite only the network dial of this test to loopback. The HTTP Host, URL,
// auth and default TLS/redirect policies continue to match the configured host.
func TestPrivateMCPTransport(t *testing.T) {
	for _, kind := range []string{"success", "redirect", "bad-tls"} {
		t.Run(kind, func(t *testing.T) {
			var connections, landed atomic.Int32
			h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				landed.Add(1)
				if r.Host != "10.42.0.25:5225" || r.URL.Path != "/mcp" || r.Header.Get("Authorization") != "Bearer synthetic" {
					t.Errorf("unexpected request: host=%s path=%s", r.Host, r.URL.Path)
				}
				if kind == "redirect" {
					http.Redirect(w, r, "http://10.42.0.25:5225/other", http.StatusTemporaryRedirect)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
			})
			scheme := "http"
			var srv *httptest.Server
			if kind == "bad-tls" {
				scheme = "https"
				srv = httptest.NewTLSServer(h)
			} else {
				srv = httptest.NewServer(h)
			}
			defer srv.Close()
			ep, err := parseEndpoint(scheme + "://10.42.0.25:5225/mcp")
			if err != nil {
				t.Fatal(err)
			}
			m, err := newMCP(ep, "synthetic")
			if err != nil {
				t.Fatal(err)
			}
			defer m.close()
			transport := m.client.Transport.(*http.Transport)
			if transport.Proxy != nil {
				t.Fatal("MCP must not use environment proxies")
			}
			transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
				connections.Add(1)
				if addr != "10.42.0.25:5225" {
					t.Errorf("unexpected dial address: %s", addr)
				}
				return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
			}
			err = m.rpc(context.Background(), "test", nil, nil)
			if connections.Load() != 1 {
				t.Errorf("unexpected connection count: %d", connections.Load())
			}
			switch kind {
			case "success":
				if err != nil || landed.Load() != 1 {
					t.Fatal("LAN MCP request failed", err)
				}
			case "redirect":
				if err == nil || !strings.Contains(err.Error(), "拒绝 MCP 重定向") || landed.Load() != 1 {
					t.Fatal("redirect was not blocked", err)
				}
			case "bad-tls":
				if err == nil || !strings.Contains(err.Error(), "certificate") || landed.Load() != 0 {
					t.Fatal("untrusted or mismatched TLS certificate was accepted", err)
				}
			}
		})
	}
}
