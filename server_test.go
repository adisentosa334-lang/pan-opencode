package main

import (
	"context"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type testLogWriter struct{ t *testing.T }

func (w testLogWriter) Write(p []byte) (int, error) {
	w.t.Log(strings.TrimSpace(string(p)))
	return len(p), nil
}

func testServer(t *testing.T, upstream string, rot *Rotator) *Server {
	t.Helper()
	client, err := newUpstreamClient("")
	if err != nil {
		t.Fatal(err)
	}
	return &Server{
		cfg: Config{
			Upstream:    upstream,
			OpenCodeKey: "public",
			APIKey:      "secret",
			MaxRetries:  2,
			ModelsTTL:   time.Minute,
		},
		client:  client,
		rotator: rot,
		logger:  log.New(testLogWriter{t}, "", 0),
	}
}

func TestAuthRequired(t *testing.T) {
	s := testServer(t, "http://127.0.0.1:1", nil)
	mux := http.NewServeMux()
	mux.Handle("/v1/", s.auth(s.handleV1))
	req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestFreeModelRoutesToInferenceGate(t *testing.T) {
	var gotPath, gotAuth, gotClient string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/zen/v1/models" {
			io.WriteString(w, `{"data":[]}`)
			return
		}
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotClient = r.Header.Get("x-opencode-client")
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"ok":true}`)
	}))
	defer up.Close()

	s := testServer(t, up.URL, nil)
	body := `{"model":"deepseek-v4.1-flash-free","messages":[{"role":"user","content":"hi"}]}`
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer secret")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux := http.NewServeMux()
	mux.Handle("/v1/", s.auth(s.handleV1))
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if gotPath != "/inference/openai/v1/chat/completions" {
		t.Fatalf("upstream path = %q", gotPath)
	}
	if gotAuth != "Bearer public" {
		t.Fatalf("upstream auth = %q (local key must not leak)", gotAuth)
	}
	if gotClient != "cli" {
		t.Fatalf("x-opencode-client = %q", gotClient)
	}
}

func TestPaidModelRoutesToZen(t *testing.T) {
	var gotPath string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/zen/v1/models" {
			io.WriteString(w, `{"data":[]}`)
			return
		}
		gotPath = r.URL.Path
		io.WriteString(w, `{}`)
	}))
	defer up.Close()
	s := testServer(t, up.URL, nil)
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"opencode/deepseek-v4-pro","messages":[]}`))
	req.Header.Set("Authorization", "Bearer secret")
	rec := httptest.NewRecorder()
	s.handleV1(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if gotPath != "/zen/v1/chat/completions" {
		t.Fatalf("upstream path = %q", gotPath)
	}
}

func TestFreeLimitRotatesAndRetries(t *testing.T) {
	var calls, rotations atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/zen/v1/models" {
			io.WriteString(w, `{"data":[]}`)
			return
		}
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			io.WriteString(w, `{"type":"error","error":{"type":"FreeUsageLimitError","message":"Free usage limit reached"}}`)
			return
		}
		io.WriteString(w, `{"id":"chatcmpl-1","choices":[]}`)
	}))
	defer up.Close()

	rot := &Rotator{Hook: func(string) bool { rotations.Add(1); return true }}
	s := testServer(t, up.URL, rot)
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"deepseek-v4.1-flash-free","messages":[]}`))
	req.Header.Set("Authorization", "Bearer secret")
	rec := httptest.NewRecorder()
	s.handleV1(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if calls.Load() != 2 {
		t.Fatalf("upstream calls = %d, want 2 (429 then retry)", calls.Load())
	}
	if rotations.Load() != 1 {
		t.Fatalf("rotations = %d, want 1", rotations.Load())
	}
}

func TestFreeModelsMarkedAndCacheKeepsBody(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/zen/v1/models" {
			t.Fatalf("path = %s", r.URL.Path)
		}
		io.WriteString(w, `{"object":"list","data":[
			{"id":"deepseek-v4.1-flash-free","name":"DeepSeek Flash"},
			{"id":"deepseek-v4.1-flash","name":"DeepSeek Paid"}
		]}`)
	}))
	defer up.Close()
	s := testServer(t, up.URL, nil)
	body, err := s.fetchModels(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"free":true`) || !strings.Contains(string(body), "DeepSeek Flash [FREE]") {
		t.Fatalf("free markers missing: %s", body)
	}
	if strings.Contains(string(body), "DeepSeek Paid [FREE]") {
		t.Fatalf("paid model marked free: %s", body)
	}
	cached, err := s.fetchModels(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cached), "DeepSeek Flash [FREE]") {
		t.Fatalf("cache lost model metadata: %s", cached)
	}
}

func TestStreamingPassthrough(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/zen/v1/models" {
			io.WriteString(w, `{"data":[]}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fl := w.(http.Flusher)
		io.WriteString(w, "data: {\"a\":1}\n\n")
		fl.Flush()
		io.WriteString(w, "data: [DONE]\n\n")
		fl.Flush()
	}))
	defer up.Close()
	s := testServer(t, up.URL, nil)
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"deepseek-v4.1-flash-free","stream":true,"messages":[]}`))
	rec := httptest.NewRecorder()
	s.handleV1(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	got := rec.Body.String()
	if !strings.Contains(got, `data: {"a":1}`) || !strings.Contains(got, "data: [DONE]") {
		t.Fatalf("stream body = %q", got)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content-type = %q", ct)
	}
}
