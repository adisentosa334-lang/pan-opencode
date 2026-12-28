// pan-opencode: OpenAI-compatible gateway to OpenCode with egress proxy rotation,
// exposed publicly through a Cloudflare tunnel for PanRouter-Go.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type Config struct {
	Listen       string
	Proxy        string
	Upstream     string
	OpenCodeKey  string
	APIKey       string
	RotateCmd    string
	MaxRetries   int
	Tunnel       bool
	TunnelToken  string
	TunnelConfig string
	Cloudflared  string
	ModelsTTL    time.Duration
	WarpCLI      string
	ProxyPool    string
	EgressMode   string
	TorAddr      string
	PublicURL    string
	IPv4Only     bool
}

func env(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func envBool(key string, def bool) bool {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		b, err := strconv.ParseBool(v)
		if err == nil {
			return b
		}
	}
	return def
}

func loadAPIKey(flagVal string) string {
	if v := strings.TrimSpace(flagVal); v != "" {
		return v
	}
	if v := strings.TrimSpace(os.Getenv("PANOPENCODE_API_KEY")); v != "" {
		return v
	}
	path := "api-key.txt"
	if b, err := os.ReadFile(path); err == nil {
		if k := strings.TrimSpace(string(b)); k != "" {
			return k
		}
	}
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		log.Fatalf("generate api key: %v", err)
	}
	key := "pk_" + hex.EncodeToString(buf)
	if err := os.WriteFile(path, []byte(key+"\n"), 0o600); err != nil {
		log.Printf("warning: could not persist %s: %v", path, err)
	}
	return key
}

func findCloudflared(explicit string) string {
	if explicit != "" {
		return explicit
	}
	if v := strings.TrimSpace(os.Getenv("CLOUDFLARED")); v != "" {
		return v
	}
	exeDir := "."
	if exe, err := os.Executable(); err == nil {
		exeDir = filepath.Dir(exe)
	}
	for _, p := range []string{filepath.Join(exeDir, "cloudflared.exe"), filepath.Join(exeDir, "cloudflared"), `C:\cloudflared\cloudflared.exe`, "/usr/local/bin/cloudflared", "/usr/bin/cloudflared"} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			if abs, aerr := filepath.Abs(p); aerr == nil {
				return abs
			}
			return p
		}
	}
	return "cloudflared"
}

func findWarpCLI() string {
	if v := strings.TrimSpace(os.Getenv("WARP_CLI")); v != "" {
		return v
	}
	candidates := []string{
		`C:\Program Files\Cloudflare\Cloudflare WARP\warp-cli.exe`,
		`C:\Program Files (x86)\Cloudflare\Cloudflare WARP\warp-cli.exe`,
	}
	if la := os.Getenv("LOCALAPPDATA"); la != "" {
		candidates = append(candidates, filepath.Join(la, "Cloudflare", "Cloudflare WARP", "warp-cli.exe"))
	}
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return "warp-cli"
}

func detectOpenhopProxy() string {
	const candidate = "http://127.0.0.1:41987"
	conn, err := net.DialTimeout("tcp", "127.0.0.1:41987", 500*time.Millisecond)
	if err != nil {
		log.Printf("openhop proxy %s not listening; using direct upstream", candidate)
		return ""
	}
	_ = conn.Close()
	log.Printf("using openhop proxy %s", candidate)
	return candidate
}

func main() {
	var cfg Config
	flag.StringVar(&cfg.Listen, "listen", env("PANOPENCODE_LISTEN", "127.0.0.1:8787"), "listen address")
	flag.StringVar(&cfg.Proxy, "proxy", env("PANOPENCODE_PROXY", "auto"), "upstream HTTP proxy URL, direct to disable, auto to use 127.0.0.1:41987 when listening")
	flag.StringVar(&cfg.Upstream, "upstream", env("PANOPENCODE_UPSTREAM", "https://opencode.ai"), "OpenCode upstream origin")
	flag.StringVar(&cfg.OpenCodeKey, "opencode-key", env("OPENCODE_API_KEY", "public"), "OpenCode API key (public for free tier)")
	flag.StringVar(&cfg.APIKey, "api-key", "", "incoming API key (default: env PANOPENCODE_API_KEY or api-key.txt)")
	flag.StringVar(&cfg.RotateCmd, "rotate-cmd", env("PANOPENCODE_ROTATE_CMD", ""), "shell command to rotate egress IP on free-limit")
	flag.IntVar(&cfg.MaxRetries, "max-retries", 3, "retries after egress rotation on free-limit")
	flag.BoolVar(&cfg.Tunnel, "tunnel", false, "also start a Cloudflare tunnel and print the public URL")
	flag.StringVar(&cfg.TunnelToken, "tunnel-token", env("CLOUDFLARE_TUNNEL_TOKEN", ""), "Cloudflare named tunnel token (empty: quick trycloudflare.com tunnel)")
	flag.StringVar(&cfg.TunnelConfig, "tunnel-config", env("PANOPENCODE_TUNNEL_CONFIG", ""), "cloudflared config.yml for a named tunnel (used when no token)")
	flag.StringVar(&cfg.Cloudflared, "cloudflared", "", "path to cloudflared")
	flag.StringVar(&cfg.ProxyPool, "proxy-pool", env("PANOPENCODE_PROXY_POOL", ""), "newline/whitespace-separated proxy pool for egressMode=pool")
	flag.BoolVar(&cfg.IPv4Only, "ipv4", envBool("PANOPENCODE_IPV4", false), "force IPv4-only upstream dialing (skip IPv6 egress)")
	flag.DurationVar(&cfg.ModelsTTL, "models-ttl", 10*time.Minute, "cache TTL for /v1/models")
	flag.Parse()

	cfg.APIKey = loadAPIKey(cfg.APIKey)
	ring := &logRing{}
	log.SetOutput(io.MultiWriter(os.Stderr, ring))
	appCfg, exists, err := loadAppConfig()
	if err != nil {
		log.Printf("config.json unreadable (%v); using flag defaults", err)
	}
	if !exists {
		appCfg = defaultAppConfig(cfg)
		if err := saveAppConfig(appCfg); err != nil {
			log.Printf("could not write config.json: %v", err)
		}
	}
	cfg.OpenCodeKey = appCfg.OpenCodeKey
	cfg.MaxRetries = appCfg.MaxRetries
	cfg.RotateCmd = appCfg.RotateCmd
	cfg.EgressMode = appCfg.EgressMode
	cfg.TorAddr = appCfg.TorAddr
	// The -proxy-pool flag (which defaults to the PANOPENCODE_PROXY_POOL
	// environment) wins over a saved config.json; a saved pool keeps working
	// when no flag or env is set.
	if cfg.ProxyPool == "" {
		cfg.ProxyPool = appCfg.ProxyPool
	}
	if strings.TrimSpace(cfg.ProxyPool) != "" {
		appCfg.ProxyPool = cfg.ProxyPool
		appCfg.EgressMode = "pool"
	}
	// -ipv4 / PANOPENCODE_IPV4 wins over the saved config.json.
	if cfg.IPv4Only {
		appCfg.IPv4Only = true
	}
	cfg.ProxyPool = appCfg.ProxyPool
	cfg.Proxy = appCfg.ProxyURL
	cfg.Cloudflared = findCloudflared(cfg.Cloudflared)
	cfg.WarpCLI = findWarpCLI()

	client, effective, err := buildClient(appCfg)
	if err != nil {
		log.Fatalf("proxy config: %v", err)
	}

	pool, err := buildEgressPool(appCfg)
	if err != nil {
		log.Fatalf("proxy pool config: %v", err)
	}

	rotator := &Rotator{Cmd: appCfg.RotateCmd, WarpCLI: cfg.WarpCLI, Mode: appCfg.EgressMode}

	srv := &Server{
		cfg:       cfg,
		app:       appCfg,
		apiKey:    cfg.APIKey,
		effective: effective,
		client:    client,
		pool:      pool,
		rotator:   rotator,
		ledger:    loadLedger(),
		logger:    log.Default(),
		started:   time.Now(),
		logRing:   ring,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"ok":true}`)
	})
	mux.Handle("/v1/", srv.auth(srv.handleV1))
	mux.Handle("/api/", srv.auth(srv.handleAPI))
	mux.Handle("/", staticHandler())

	httpSrv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           mux,
		ReadHeaderTimeout: 15 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	localURL := "http://" + cfg.Listen
	log.Printf("pan-opencode listening on %s (egress=%s mode=%s upstream=%s)", cfg.Listen, effective, appCfg.EgressMode, cfg.Upstream)
	log.Printf("incoming API key: %s", cfg.APIKey)

	go func() {
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("listen: %v", err)
		}
	}()

	if cfg.Tunnel {
		go func() {
			// give the listener a moment
			time.Sleep(500 * time.Millisecond)
			publicURL, err := runTunnel(ctx, cfg, localURL, cfg.APIKey)
			if err != nil {
				log.Printf("cloudflare tunnel: %v", err)
			} else if publicURL != "" {
				log.Printf("PanRouter-Go provider baseUrl: %s/v1", publicURL)
				log.Printf("PanRouter-Go apiKey: %s", cfg.APIKey)
			}
		}()
	}

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
}
