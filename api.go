package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

type logRing struct {
	mu    sync.Mutex
	lines []string
	max   int
}

func (r *logRing) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.max == 0 {
		r.max = 300
	}
	for _, line := range strings.Split(strings.TrimRight(string(p), "\n"), "\n") {
		if line == "" {
			continue
		}
		r.lines = append(r.lines, line)
	}
	if len(r.lines) > r.max {
		r.lines = r.lines[len(r.lines)-r.max:]
	}
	return len(p), nil
}

func (r *logRing) Lines() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, len(r.lines))
	copy(out, r.lines)
	return out
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) handleAPI(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/api/status":
		if r.Method != http.MethodGet {
			writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "GET only")
			return
		}
		s.apiStatus(w, r)
	case "/api/config":
		switch r.Method {
		case http.MethodGet:
			s.apiGetConfig(w)
		case http.MethodPut:
			s.apiPutConfig(w, r)
		default:
			writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "GET or PUT")
		}
	case "/api/key":
		if r.Method != http.MethodGet {
			writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "GET only")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"apiKey": s.getAPIKey()})
	case "/api/key/regenerate":
		if r.Method != http.MethodPost {
			writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST only")
			return
		}
		s.apiRegenerateKey(w)
	case "/api/egress/test":
		if r.Method != http.MethodPost {
			writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST only")
			return
		}
		s.mu.Lock()
		s.ipAt = time.Time{}
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, s.currentIP(r.Context()))
	case "/api/warp/status":
		if r.Method != http.MethodGet {
			writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "GET only")
			return
		}
		writeJSON(w, http.StatusOK, s.warpStatus())
	case "/api/warp/action":
		if r.Method != http.MethodPost {
			writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST only")
			return
		}
		s.apiWarpAction(w, r)
	case "/api/tor/status":
		if r.Method != http.MethodGet {
			writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "GET only")
			return
		}
		writeJSON(w, http.StatusOK, s.torStatus())
	case "/api/tor/rotate":
		if r.Method != http.MethodPost {
			writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST only")
			return
		}
		ok, msg := torNewNYM()
		writeJSON(w, http.StatusOK, map[string]any{"ok": ok, "message": msg})
	case "/api/opencode/status":
		if r.Method != http.MethodGet {
			writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "GET only")
			return
		}
		s.apiOpenCodeStatus(w)
	case "/api/opencode/import":
		if r.Method != http.MethodPost {
			writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST only")
			return
		}
		s.apiOpenCodeImport(w)
	case "/api/opencode/test":
		if r.Method != http.MethodPost {
			writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST only")
			return
		}
		s.apiOpenCodeTest(w, r)
	case "/api/logs":
		if r.Method != http.MethodGet {
			writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "GET only")
			return
		}
		lines := []string{}
		if s.logRing != nil {
			lines = s.logRing.Lines()
		}
		writeJSON(w, http.StatusOK, map[string]any{"lines": lines})
	default:
		writeJSONError(w, http.StatusNotFound, "not_found", "unknown API path")
	}
}

func (s *Server) apiOpenCodeStatus(w http.ResponseWriter) {
	cli := findOpenCodeCLI()
	version := openCodeCLIVersion(cli)
	authPath := openCodeAuthFile()
	providers := []authProvider{}
	authErr := ""
	if authPath != "" {
		m, err := loadOpenCodeAuth(authPath)
		if err != nil {
			authErr = err.Error()
		} else {
			for _, p := range m {
				providers = append(providers, p)
			}
		}
	}
	cfgKey := s.getApp().OpenCodeKey
	matchesCLI := false
	for _, p := range providers {
		if p.Key != "" && p.Key == cfgKey {
			matchesCLI = true
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"cli":        cli,
		"version":    version,
		"authFile":   authPath,
		"authExists": authPath != "",
		"authError":  authErr,
		"providers":  providers,
		"configKey":  maskKey(cfgKey),
		"keyMatches": matchesCLI,
		"loginCmd":   openCodeLoginCommand(cli),
	})
}

func (s *Server) apiOpenCodeImport(w http.ResponseWriter) {
	key, provider, err := importOpenCodeKey()
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "import_failed", err.Error())
		return
	}
	app := s.getApp()
	app.OpenCodeKey = key
	if err := saveAppConfig(app); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "save_failed", err.Error())
		return
	}
	s.setApp(app)
	cfg := s.getCfg()
	cfg.OpenCodeKey = key
	s.setCfg(cfg)
	s.mu.Lock()
	s.modelsAt = time.Time{}
	s.mu.Unlock()
	if s.logger != nil {
		s.logger.Printf("opencode key imported from CLI provider %s (%s)", provider, maskKey(key))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"saved":     true,
		"provider":  provider,
		"maskedKey": maskKey(key),
	})
}

func (s *Server) apiOpenCodeTest(w http.ResponseWriter, r *http.Request) {
	cfg := s.getCfg()
	key := strings.TrimSpace(s.getApp().OpenCodeKey)
	if key == "" {
		writeJSONError(w, http.StatusBadRequest, "bad_request", "OpenCode API key is empty")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	u := strings.TrimRight(cfg.Upstream, "/") + "/zen/v1/models"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, "upstream_error", err.Error())
		return
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("x-opencode-client", "desktop")
	req.Header.Set("User-Agent", "opencode/1.19.4")
	resp, err := s.httpClient().Do(req)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "status": 0, "message": err.Error()})
		return
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	message := "key valid"
	ok := resp.StatusCode == http.StatusOK
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		message = "key ditolak upstream"
	case http.StatusPaymentRequired:
		message = "key valid, tetapi saldo OpenCode kosong"
	case http.StatusTooManyRequests:
		message = "key valid, tetapi IP ini kena free limit"
	default:
		message = fmt.Sprintf("upstream HTTP %d", resp.StatusCode)
	}
	if s.logger != nil {
		s.logger.Printf("opencode key test: HTTP %d (%s)", resp.StatusCode, message)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": ok, "status": resp.StatusCode, "message": message})
}

func (s *Server) apiStatus(w http.ResponseWriter, r *http.Request) {
	cfg := s.getCfg()
	app := s.getApp()
	up := 0
	if !s.started.IsZero() {
		up = int(time.Since(s.started).Seconds())
	}
	s.mu.Lock()
	modelsCached := s.models != nil
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"version":   "pan-opencode",
		"uptimeSec": up,
		"egress": map[string]any{
			"mode":      app.EgressMode,
			"effective": s.getEffective(),
			"proxyUrl":  app.ProxyURL,
			"torAddr":   app.TorAddr,
			"upstream":  cfg.Upstream,
			"ipv4Only":  app.IPv4Only,
		},
		"tunnel": map[string]any{
			"publicUrl": publicBaseURL(cfg),
		},
		"warp":   s.warpStatus(),
		"tor":    s.torStatus(),
		"ip":     s.currentIP(r.Context()),
		"ledger": s.ledgerStats(r.Context()),
		"models": map[string]any{"cached": modelsCached},
	})
}

func (s *Server) apiGetConfig(w http.ResponseWriter) {
	app := s.getApp()
	normalizeAppConfig(&app)
	writeJSON(w, http.StatusOK, app)
}

func (s *Server) apiPutConfig(w http.ResponseWriter, r *http.Request) {
	var next AppConfig
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&next); err != nil {
		writeJSONError(w, http.StatusBadRequest, "bad_request", "invalid JSON")
		return
	}
	normalizeAppConfig(&next)
	if err := validateAppConfig(next); err != nil {
		writeJSONError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	client, effective, err := buildClient(next)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if next.EgressMode == "pool" {
		p, perr := buildEgressPool(next)
		if perr != nil {
			writeJSONError(w, http.StatusBadRequest, "bad_request", perr.Error())
			return
		}
		s.setPool(p)
	} else {
		s.setPool(nil)
	}
	if err := saveAppConfig(next); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "save_failed", err.Error())
		return
	}
	s.setApp(next)
	s.setClient(client)
	cfg := s.getCfg()
	cfg.OpenCodeKey = next.OpenCodeKey
	cfg.MaxRetries = next.MaxRetries
	cfg.RotateCmd = next.RotateCmd
	cfg.EgressMode = next.EgressMode
	cfg.TorAddr = next.TorAddr
	cfg.PublicURL = next.PublicURL
	s.setCfg(cfg)
	if s.rotator != nil {
		s.rotator.Cmd = next.RotateCmd
		s.rotator.Mode = next.EgressMode
		s.rotator.WarpCLI = cfg.WarpCLI
	}
	s.mu.Lock()
	s.modelsAt = time.Time{}
	s.ipAt = time.Time{}
	s.mu.Unlock()
	s.closeIdle()
	if s.logger != nil {
		s.logger.Printf("config updated: mode=%s effective=%s maxRetries=%d", next.EgressMode, effective, next.MaxRetries)
	}
	writeJSON(w, http.StatusOK, map[string]any{"config": next, "effective": effective})
}

func generateAPIKey() string {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("pk_%d", time.Now().UnixNano())
	}
	return "pk_" + hex.EncodeToString(buf)
}

func (s *Server) apiRegenerateKey(w http.ResponseWriter) {
	key := generateAPIKey()
	if err := os.WriteFile("api-key.txt", []byte(key+"\n"), 0o600); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "save_failed", err.Error())
		return
	}
	s.setAPIKey(key)
	if s.logger != nil {
		s.logger.Printf("api key regenerated")
	}
	writeJSON(w, http.StatusOK, map[string]any{"apiKey": key})
}

func (s *Server) warpCmd(timeout time.Duration, args ...string) (string, error) {
	cfg := s.getCfg()
	if cfg.WarpCLI == "" {
		return "", fmt.Errorf("warp-cli not found")
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, cfg.WarpCLI, args...)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func (s *Server) warpStatus() map[string]any {
	cfg := s.getCfg()
	out, err := s.warpCmd(4*time.Second, "-j", "status")
	if err != nil {
		// fall back to plain status output
		out2, err2 := s.warpCmd(4*time.Second, "status")
		if out2 != "" {
			out = out2
		}
		if err2 != nil {
			err = err2
		}
	}
	low := strings.ToLower(out)
	connected := strings.Contains(low, "connected") && !strings.Contains(low, "disconnected")
	msg := out
	if err != nil && msg == "" {
		msg = err.Error()
	}
	if len(msg) > 2000 {
		msg = msg[:2000]
	}
	return map[string]any{
		"cli":       cfg.WarpCLI,
		"available": err == nil,
		"connected": connected,
		"status":    msg,
		"error":     errString(err),
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (s *Server) apiWarpAction(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action string `json:"action"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "bad_request", "invalid JSON")
		return
	}
	ctx := r.Context()
	var out string
	var err error
	switch req.Action {
	case "connect", "disconnect":
		out, err = s.warpCmd(20*time.Second, req.Action)
	case "rotate-keys":
		out, err = s.warpCmd(20*time.Second, "tunnel", "rotate-keys")
	case "endpoint-reset":
		out, err = s.warpCmd(20*time.Second, "tunnel", "endpoint", "reset")
	case "hop":
		cfg := s.getCfg()
		tmp := &Rotator{WarpCLI: cfg.WarpCLI}
		if !tmp.hopWarp(ctx) {
			err = fmt.Errorf("WARP hop failed (is the CloudflareWARP daemon running?)")
		}
		out = "WARP hop finished"
	case "status":
		// no-op, status returned below
	default:
		writeJSONError(w, http.StatusBadRequest, "bad_request", "unknown action")
		return
	}
	if s.logger != nil {
		s.logger.Printf("warp action %s: ok=%v err=%v", req.Action, err == nil, err)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     err == nil,
		"output": out,
		"error":  errString(err),
		"status": s.warpStatus(),
	})
}

func portListening(addr string) bool {
	conn, err := net.DialTimeout("tcp", addr, 400*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func (s *Server) torStatus() map[string]any {
	app := s.getApp()
	return map[string]any{
		"mode":        app.EgressMode,
		"addr":        app.TorAddr,
		"socks":       map[string]bool{"9050": portListening("127.0.0.1:9050"), "9150": portListening("127.0.0.1:9150")},
		"control":     map[string]bool{"9051": portListening("127.0.0.1:9051"), "9151": portListening("127.0.0.1:9151")},
		"configuredUp": portListening(app.TorAddr),
	}
}

func (s *Server) currentIP(ctx context.Context) egressIP {
	s.mu.Lock()
	if !s.ipAt.IsZero() && time.Since(s.ipAt) < 8*time.Second {
		cached := s.ipCache
		s.mu.Unlock()
		return cached
	}
	s.mu.Unlock()

	cctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	// Probe the upstream origin itself: the quota meter is keyed on the
	// egress Cloudflare sees for THIS domain, and per-domain routing (e.g.
	// a router rule that sends only opencode.ai to a cellular line) makes
	// generic WAN probes (ipify, cloudflare.com) report the wrong block.
	var res egressIP
	orig := s.getCfg().Upstream
	if u, uerr := url.Parse(orig); uerr == nil && u.Host != "" {
		req, err := http.NewRequestWithContext(cctx, http.MethodGet, strings.TrimRight(orig, "/")+"/cdn-cgi/trace", nil)
		if err != nil {
			res.Err = err.Error()
		} else {
			resp, derr := s.httpClient().Do(req)
			if derr != nil {
				res.Err = derr.Error()
			} else {
				body, rerr := io.ReadAll(io.LimitReader(resp.Body, 16<<10))
				resp.Body.Close()
				if rerr != nil {
					res.Err = rerr.Error()
				} else {
					for _, line := range strings.Split(string(body), "\n") {
						k, v, ok := strings.Cut(line, "=")
						if !ok {
							continue
						}
						switch k {
						case "ip":
							res.IP = v
						case "warp":
							res.Warp = v
						case "colo":
							res.Colo = v
						}
					}
				}
			}
		}
	}
	if res.IP == "" {
		// Not a Cloudflare-fronted origin: fall back to a plain echo.
		fall := "https://api.ipify.org"
		if s.getApp().IPv4Only {
			fall = "https://api4.ipify.org"
		}
		req, err := http.NewRequestWithContext(cctx, http.MethodGet, fall, nil)
		if err != nil {
			res.Err = err.Error()
		} else {
			resp, derr := s.httpClient().Do(req)
			if derr != nil {
				res.Err = derr.Error()
			} else {
				body, rerr := io.ReadAll(io.LimitReader(resp.Body, 16<<10))
				resp.Body.Close()
				if rerr != nil {
					res.Err = rerr.Error()
				} else {
					res.IP = strings.TrimSpace(string(body))
				}
			}
		}
	}
	if res.IP == "" && res.Err == "" {
		res.Err = "no egress ip"
	}
	s.mu.Lock()
	s.ipCache = res
	s.ipAt = time.Now()
	s.mu.Unlock()
	return res
}
