package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestConfigValidation(t *testing.T) {
	a := defaultAppConfig(Config{Proxy: "auto", MaxRetries: 3, OpenCodeKey: "public"})
	if a.EgressMode != "auto" || a.MaxRetries != 3 || a.OpenCodeKey != "public" {
		t.Fatalf("defaults = %+v", a)
	}
	bad := a
	bad.EgressMode = "proxy"
	bad.ProxyURL = "not a url"
	if err := validateAppConfig(bad); err == nil {
		t.Fatal("expected invalid proxy URL to fail")
	}
	badTor := a
	badTor.EgressMode = "tor"
	badTor.TorAddr = "no-port"
	if err := validateAppConfig(badTor); err == nil {
		t.Fatal("expected invalid tor address to fail")
	}
	good := a
	good.EgressMode = "tor"
	good.TorAddr = "127.0.0.1:9050"
	if err := validateAppConfig(good); err != nil {
		t.Fatalf("valid tor config rejected: %v", err)
	}
}

func TestAPIAuthAndConfig(t *testing.T) {
	s := testServer(t, "http://127.0.0.1:1", nil)
	s.setApp(defaultAppConfig(Config{Proxy: "auto", MaxRetries: 3, OpenCodeKey: "public"}))
	s.setEffective("direct")

	mux := http.NewServeMux()
	mux.Handle("/api/", s.auth(s.handleAPI))

	req := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("no auth status = %d, want 401", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/config", nil)
	req.Header.Set("Authorization", "Bearer secret")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"egressMode":"auto"`) {
		t.Fatalf("config status = %d body=%s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodPut, "/api/config", strings.NewReader(`{"egressMode":"proxy","proxyUrl":"bad"}`))
	req.Header.Set("Authorization", "Bearer secret")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad config status = %d, want 400", rec.Code)
	}
}

func TestSocks5DialContext(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		buf := make([]byte, 512)
		n, _ := conn.Read(buf)
		if n < 3 || buf[0] != 0x05 {
			return
		}
		_, _ = conn.Write([]byte{0x05, 0x00})
		n, _ = conn.Read(buf)
		if n < 4 || buf[1] != 0x01 {
			return
		}
		// success reply, IPv4 0.0.0.0:0
		_, _ = conn.Write([]byte{0x05, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		n, _ = conn.Read(buf)
		if n > 0 {
			_, _ = conn.Write([]byte("pong"))
		}
	}()

	dial := socks5DialContext(ln.Addr().String())
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, err := dial(ctx, "tcp", "example.com:80")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	resp := make([]byte, 4)
	if _, err := io.ReadFull(conn, resp); err != nil {
		t.Fatal(err)
	}
	if string(resp) != "pong" {
		t.Fatalf("echo = %q, want pong", resp)
	}
}

func TestMaskKeyAndAuthParsing(t *testing.T) {
	if got := maskKey("oc_sk_2a56f8e10b09_wTuhws-l4PEBKUs44R6515s_aP0gxW3r"); got != "oc_sk_...xW3r" {
		t.Fatalf("mask = %q", got)
	}
	dir := t.TempDir()
	path := dir + "/auth.json"
	body := `{"opencode":{"key":"oc_sk_secret_value_123456","type":"api"}}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	providers, err := loadOpenCodeAuth(path)
	if err != nil {
		t.Fatal(err)
	}
	p, ok := providers["opencode"]
	if !ok || p.Key != "oc_sk_secret_value_123456" || !p.HasKey {
		t.Fatalf("provider = %+v", p)
	}
	b, _ := json.Marshal(p)
	if strings.Contains(string(b), "oc_sk_secret_value_123456") {
		t.Fatalf("provider JSON leaked the key: %s", b)
	}
}

func TestTorStatusReportsPorts(t *testing.T) {
	s := testServer(t, "http://127.0.0.1:1", nil)
	s.setApp(AppConfig{EgressMode: "tor", TorAddr: "127.0.0.1:1"})
	st := s.torStatus()
	if st["addr"] != "127.0.0.1:1" {
		t.Fatalf("addr = %v", st["addr"])
	}
	if _, ok := st["socks"].(map[string]bool); !ok {
		t.Fatalf("socks shape = %T", st["socks"])
	}
}
