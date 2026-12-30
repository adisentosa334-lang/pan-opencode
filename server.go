package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const maxBodyBytes = 32 << 20

// hop-by-hop headers that must not be forwarded.
var hopHeaders = map[string]bool{
	"Connection":          true,
	"Keep-Alive":          true,
	"Proxy-Authenticate":  true,
	"Proxy-Authorization": true,
	"Te":                  true,
	"Trailer":             true,
	"Transfer-Encoding":   true,
	"Upgrade":             true,
	"Content-Length":      true,
	"Accept-Encoding":     true,
	"Host":                true,
	"Authorization":       true,
	"X-Api-Key":           true,
	"Cookie":              true,
}

type Server struct {
	cfgMu    sync.RWMutex
	cfg      Config
	appMu    sync.RWMutex
	app      AppConfig
	keyMu    sync.RWMutex
	apiKey   string
	clientMu sync.RWMutex
	client   *http.Client
	rotator  *Rotator
	pool     *EgressPool
	ledger   *ledgerState
	logger   *log.Logger

	mu        sync.Mutex
	models    map[string]modelEntry
	modelsAt  time.Time
	modelsRaw []byte
	ipCache   egressIP
	ipAt      time.Time
	started   time.Time
	effective string
	logRing   *logRing
}

type egressIP struct {
	IP   string `json:"ip"`
	Warp string `json:"warp"`
	Colo string `json:"colo"`
	Err  string `json:"error,omitempty"`
}

type modelEntry struct {
	ID  string `json:"id"`
	API map[string]struct {
		BaseURL string `json:"base_url"`
	} `json:"api"`
}

func newUpstreamClient(proxyRaw string) (*http.Client, error) {
	tr := &http.Transport{
		DisableCompression:    true,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 0,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
	}
	if proxyRaw != "" {
		u, err := url.Parse(proxyRaw)
		if err != nil {
			return nil, fmt.Errorf("parse proxy %q: %w", proxyRaw, err)
		}
		tr.Proxy = http.ProxyURL(u)
	}
	return &http.Client{Transport: tr}, nil
}

func (s *Server) getCfg() Config {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	return s.cfg
}

func (s *Server) setCfg(c Config) {
	s.cfgMu.Lock()
	s.cfg = c
	s.cfgMu.Unlock()
}

func (s *Server) getApp() AppConfig {
	s.appMu.RLock()
	defer s.appMu.RUnlock()
	return s.app
}

func (s *Server) setApp(a AppConfig) {
	s.appMu.Lock()
	s.app = a
	s.appMu.Unlock()
}

func (s *Server) getEffective() string {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	return s.effective
}

func (s *Server) setEffective(v string) {
	s.cfgMu.Lock()
	s.effective = v
	s.cfgMu.Unlock()
}

func (s *Server) getAPIKey() string {
	s.keyMu.RLock()
	k := s.apiKey
	s.keyMu.RUnlock()
	if k != "" {
		return k
	}
	return s.getCfg().APIKey
}

func (s *Server) setAPIKey(k string) {
	s.keyMu.Lock()
	s.apiKey = k
	s.keyMu.Unlock()
}

func (s *Server) httpClient() *http.Client {
	if p := s.getPool(); p != nil {
		if c := p.Current(); c != nil {
			return c
		}
	}
	s.clientMu.RLock()
	c := s.client
	s.clientMu.RUnlock()
	return c
}

func (s *Server) setClient(c *http.Client) {
	s.clientMu.Lock()
	s.client = c
	s.clientMu.Unlock()
}

func (s *Server) getPool() *EgressPool {
	s.appMu.RLock()
	defer s.appMu.RUnlock()
	return s.pool
}

func (s *Server) setPool(p *EgressPool) {
	s.appMu.Lock()
	s.pool = p
	s.appMu.Unlock()
}

func (s *Server) closeIdle() {
	if tr, ok := s.httpClient().Transport.(*http.Transport); ok {
		tr.CloseIdleConnections()
	}
	if p := s.getPool(); p != nil {
		p.CloseIdle()
	}
	s.mu.Lock()
	s.ipAt = time.Time{}
	s.mu.Unlock()
}

func (s *Server) auth(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.getAPIKey() == "" {
			next(w, r)
			return
		}
		got := ""
		if h := r.Header.Get("Authorization"); strings.HasPrefix(strings.ToLower(h), "bearer ") {
			got = strings.TrimSpace(h[7:])
		}
		if got == "" {
			got = strings.TrimSpace(r.Header.Get("X-API-Key"))
		}
		if got != s.getAPIKey() {
			writeJSONError(w, http.StatusUnauthorized, "invalid_api_key", "invalid API key")
			return
		}
		next(w, r)
	})
}

func writeJSONError(w http.ResponseWriter, status int, typ, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{"type": typ, "message": msg},
	})
}

func (s *Server) handleV1(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/v1/models":
		if r.Method != http.MethodGet {
			writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "GET only")
			return
		}
		s.handleModels(w, r)
	case "/v1/chat/completions":
		s.handleForward(w, r, "chat-completions", "/chat/completions")
	case "/v1/responses":
		s.handleForward(w, r, "responses", "/responses")
	case "/v1/messages":
		s.handleForward(w, r, "messages", "/messages")
	default:
		writeJSONError(w, http.StatusNotFound, "not_found", "unknown path "+r.URL.Path)
	}
}

func (s *Server) upstreamHeaders(apiKey string, free bool, messagesLane bool) map[string]string {
	h := map[string]string{
		"Authorization":     "Bearer " + apiKey,
		"x-opencode-client": "cli",
		"User-Agent":        "opencode/latest/2.6.7/cli",
	}
	if !free {
		h["x-opencode-client"] = "desktop"
		h["User-Agent"] = "opencode/1.19.4"
	}
	if messagesLane {
		h["x-api-key"] = apiKey
		h["anthropic-version"] = "2023-06-01"
	}
	return h
}

// setSessionHeaders mirrors the session trio the CLI sends: the ledger-minted
// session is repeated in every header OpenCode's router might key on.
func setSessionHeaders(h map[string]string, sess string) {
	h["x-opencode-session"] = sess
	h["x-session-affinity"] = sess
	h["x-opencode-session-id"] = sess
}

func isFreeModel(id string) bool {
	id = strings.ToLower(strings.TrimSpace(id))
	return id == "big-pickle" || strings.HasSuffix(id, "-free") || strings.HasSuffix(id, ":free")
}

// cleanModel strips a provider prefix such as "opencode/" or "panrouter/".
func cleanModel(model string) string {
	model = strings.TrimSpace(model)
	if i := strings.LastIndex(model, "/"); i >= 0 {
		return model[i+1:]
	}
	return model
}

func (s *Server) handleModels(w http.ResponseWriter, r *http.Request) {
	body, err := s.fetchModels(r.Context(), false)
	if err != nil {
		s.logger.Printf("models fetch failed: %v", err)
		writeJSONError(w, http.StatusBadGateway, "upstream_error", err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body)
}

func (s *Server) fetchModels(ctx context.Context, force bool) ([]byte, error) {
	cfg := s.getCfg()
	s.mu.Lock()
	if !force && s.modelsRaw != nil && time.Since(s.modelsAt) < cfg.ModelsTTL {
		body := s.modelsRaw
		s.mu.Unlock()
		return body, nil
	}
	s.mu.Unlock()

	u := strings.TrimRight(cfg.Upstream, "/") + "/zen/v1/models"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer public")
	req.Header.Set("x-opencode-client", "cli")
	req.Header.Set("User-Agent", "opencode/latest/2.6.7/cli")
	resp, err := s.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("upstream models status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var parsed struct {
		Data []modelEntry `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("parse models: %w", err)
	}
	m := make(map[string]modelEntry, len(parsed.Data))
	for _, e := range parsed.Data {
		m[e.ID] = e
	}
	outBody := markFreeModels(body)
	s.mu.Lock()
	s.models = m
	s.modelsAt = time.Now()
	s.modelsRaw = outBody
	s.mu.Unlock()
	return outBody, nil
}

// markFreeModels adds "free": true and a [FREE] name suffix to free-tier ids
// so the model picker can mark them.
func markFreeModels(body []byte) []byte {
	var root map[string]any
	if err := json.Unmarshal(body, &root); err != nil {
		return body
	}
	rows, ok := root["data"].([]any)
	if !ok {
		return body
	}
	for _, row := range rows {
		m, ok := row.(map[string]any)
		if !ok {
			continue
		}
		id, _ := m["id"].(string)
		if !isFreeModel(id) {
			continue
		}
		m["free"] = true
		if name, ok := m["name"].(string); ok && !strings.Contains(strings.ToUpper(name), "FREE") {
			m["name"] = name + " [FREE]"
		}
	}
	out, err := json.Marshal(root)
	if err != nil {
		return body
	}
	return out
}

// modelsList returns a stable copy for tests/formatting.
func (s *Server) modelsList() []modelEntry {
	out := make([]modelEntry, 0, len(s.models))
	for _, e := range s.models {
		out = append(out, e)
	}
	return out
}

func (s *Server) lookupLane(model, laneKey string) (basePath string, ok bool) {
	s.mu.Lock()
	m := s.models
	s.mu.Unlock()
	if m == nil {
		return "", false
	}
	e, found := m[model]
	if !found {
		return "", false
	}
	api, found := e.API[laneKey]
	if !found || api.BaseURL == "" {
		return "", false
	}
	u, err := url.Parse(api.BaseURL)
	if err != nil {
		return "", false
	}
	return strings.TrimRight(u.Path, "/"), true
}

// upstreamURL resolves the upstream URL for a model/lane.
func (s *Server) upstreamURL(model, laneKey, lanePath string) (string, bool) {
	base := strings.TrimRight(s.getCfg().Upstream, "/")
	if p, ok := s.lookupLane(model, laneKey); ok {
		return base + p + lanePath, isFreeModel(model)
	}
	free := isFreeModel(model)
	switch laneKey {
	case "chat-completions":
		if free {
			return base + "/inference/openai/v1/chat/completions", true
		}
		return base + "/zen/v1/chat/completions", false
	case "responses":
		if free {
			return base + "/inference/openai/v1/responses", true
		}
		return base + "/zen/v1/responses", false
	case "messages":
		if free {
			return base + "/inference/v1/messages", true
		}
		return base + "/zen/v1/messages", false
	}
	return base + lanePath, free
}

func (s *Server) handleForward(w http.ResponseWriter, r *http.Request, laneKey, lanePath string) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST only")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBodyBytes))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "bad_request", "cannot read body")
		return
	}
	var meta struct {
		Model string `json:"model"`
	}
	_ = json.Unmarshal(body, &meta)
	model := cleanModel(meta.Model)
	if model == "" {
		writeJSONError(w, http.StatusBadRequest, "bad_request", "missing model")
		return
	}
	// ensure the model map is populated when possible; failure falls back to heuristics
	_, _ = s.fetchModels(r.Context(), false)

	upstreamURL, free := s.upstreamURL(model, laneKey, lanePath)
	cfg := s.getCfg()
	apiKey := cfg.OpenCodeKey
	headers := s.upstreamHeaders(apiKey, free, laneKey == "messages")
	if free && s.ledger != nil {
		if shaped := ensureGateShape(body, laneKey != "chat-completions"); !bytes.Equal(shaped, body) {
			body = shaped
		}
		block := s.currentBlock(r.Context())
		sess, usable := s.ledger.sessionFor(block, time.Now())
		if !usable {
			s.logger.Printf("egress block %s in 429 cooldown, rotating", block)
			if !s.rotateAndRetry(r.Context(), "block-cooldown") {
				writeJSONError(w, http.StatusServiceUnavailable, "egress_cooled", "all egress blocks in cooldown; rotating unavailable")
				return
			}
			block = s.currentBlock(r.Context())
			sess, usable = s.ledger.sessionFor(block, time.Now())
			if !usable {
				writeJSONError(w, http.StatusServiceUnavailable, "egress_cooled", "rotated egress still in cooldown")
				return
			}
		}
		setSessionHeaders(headers, sess)
	}

	maxAttempts := cfg.MaxRetries + 1
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, upstreamURL, bytes.NewReader(body))
		if err != nil {
			writeJSONError(w, http.StatusBadGateway, "upstream_error", err.Error())
			return
		}
		copySafeHeaders(req.Header, r.Header)
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		req.Header.Set("Content-Type", "application/json")

		resp, err := s.httpClient().Do(req)
		if err != nil {
			if r.Context().Err() != nil {
				return
			}
			s.logger.Printf("upstream error (attempt %d): %v", attempt, err)
			if attempt < maxAttempts {
				s.rotateAndRetry(r.Context(), "upstream error")
				continue
			}
			writeJSONError(w, http.StatusBadGateway, "upstream_error", err.Error())
			return
		}

		if resp.StatusCode == http.StatusTooManyRequests {
			errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
			resp.Body.Close()
			if isFreeLimit(errBody) && attempt < maxAttempts {
				if free && s.ledger != nil {
					s.ledger.noteSpent(s.currentBlock(r.Context()), time.Now(), retryAfterDuration(resp.Header))
				}
				s.logger.Printf("free limit hit (attempt %d/%d), rotating egress", attempt, maxAttempts)
				if s.rotateAndRetry(r.Context(), "free-limit") {
					// The sticky session is per egress block: re-mint it for the
					// newly active block, or upstream ties the old block's risk
					// bookkeeping to the new egress.
					if free && s.ledger != nil {
						if ns, ok := s.ledger.sessionFor(s.currentBlock(r.Context()), time.Now()); ok {
							setSessionHeaders(headers, ns)
						}
					}
					continue
				}
				s.logger.Printf("rotation unavailable; returning upstream free-limit")
			}
			writeRawResponse(w, resp.StatusCode, resp.Header, errBody)
			return
		}

		streamResponse(w, resp)
		resp.Body.Close()
		return
	}
}

func isFreeLimit(body []byte) bool {
	low := strings.ToLower(string(body))
	return strings.Contains(low, "freeusagelimiterror") || strings.Contains(low, "free usage limit")
}

func (s *Server) rotateAndRetry(ctx context.Context, reason string) bool {
	if p := s.getPool(); p != nil {
		if active := p.Rotate(); active != "" {
			s.logger.Printf("rotating egress (%s): pool -> %s", reason, active)
			s.closeIdle()
			time.Sleep(500 * time.Millisecond)
			return true
		}
	}
	if s.rotator == nil || !s.rotator.Rotate(ctx, reason) {
		return false
	}
	s.closeIdle()
	time.Sleep(500 * time.Millisecond)
	return true
}

func copySafeHeaders(dst, src http.Header) {
	for k, vals := range src {
		if hopHeaders[http.CanonicalHeaderKey(k)] {
			continue
		}
		for _, v := range vals {
			dst.Add(k, v)
		}
	}
}

func writeRawResponse(w http.ResponseWriter, status int, h http.Header, body []byte) {
	for k, vals := range h {
		ck := http.CanonicalHeaderKey(k)
		if hopHeaders[ck] || ck == "Content-Length" {
			continue
		}
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(body)))
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func streamResponse(w http.ResponseWriter, resp *http.Response) {
	for k, vals := range resp.Header {
		ck := http.CanonicalHeaderKey(k)
		if hopHeaders[ck] || ck == "Content-Length" {
			continue
		}
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	fl, _ := w.(http.Flusher)
	buf := make([]byte, 32<<10)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			if fl != nil {
				fl.Flush()
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				// client disconnect or upstream reset: nothing else to send
			}
			return
		}
	}
}
