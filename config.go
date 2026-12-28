package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"
)

// AppConfig is the persisted runtime configuration edited from the web UI.
type AppConfig struct {
	EgressMode  string `json:"egressMode"`  // auto | proxy | direct | tor | pool
	ProxyURL    string `json:"proxyUrl"`    // used when egressMode=proxy (and auto probe target)
	TorAddr     string `json:"torAddr"`     // SOCKS5 address for egressMode=tor
	ProxyPool   string `json:"proxyPool"`   // whitespace/newline-separated proxy URLs for egressMode=pool
	RotateCmd   string `json:"rotateCmd"`   // optional shell command run on free-limit
	OpenCodeKey string `json:"opencodeKey"` // upstream OpenCode key ("public" for free tier)
	MaxRetries  int    `json:"maxRetries"`  // retries after rotation on free-limit
	PublicURL   string `json:"publicUrl"`   // optional override for the public base URL
	IPv4Only    bool   `json:"ipv4Only"`    // force IPv4-only upstream dialing (skip IPv6)
}

const configFile = "config.json"

func defaultAppConfig(cfg Config) AppConfig {
	mode := "auto"
	switch {
	case strings.TrimSpace(cfg.ProxyPool) != "":
		mode = "pool"
	case cfg.Proxy == "direct" || cfg.Proxy == "":
		mode = "direct"
	case cfg.Proxy == "auto":
		mode = "auto"
	default:
		mode = "proxy"
	}
	proxy := cfg.Proxy
	if proxy == "auto" || proxy == "direct" {
		proxy = "http://127.0.0.1:41987"
	}
	torAddr := cfg.TorAddr
	if torAddr == "" {
		torAddr = "127.0.0.1:9050"
	}
	return AppConfig{
		EgressMode:  mode,
		ProxyURL:    proxy,
		TorAddr:     torAddr,
		ProxyPool:   cfg.ProxyPool,
		RotateCmd:   cfg.RotateCmd,
		OpenCodeKey: cfg.OpenCodeKey,
		MaxRetries:  cfg.MaxRetries,
		IPv4Only:    cfg.IPv4Only,
	}
}

func loadAppConfig() (AppConfig, bool, error) {
	b, err := os.ReadFile(configFile)
	if errors.Is(err, os.ErrNotExist) {
		return AppConfig{}, false, nil
	}
	if err != nil {
		return AppConfig{}, false, err
	}
	var a AppConfig
	if err := json.Unmarshal(b, &a); err != nil {
		return AppConfig{}, false, err
	}
	normalizeAppConfig(&a)
	return a, true, nil
}

func saveAppConfig(a AppConfig) error {
	b, err := json.MarshalIndent(a, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(configFile, append(b, '\n'), 0o600)
}

func normalizeAppConfig(a *AppConfig) {
	switch a.EgressMode {
	case "auto", "proxy", "direct", "tor", "pool":
	default:
		a.EgressMode = "auto"
	}
	if strings.TrimSpace(a.ProxyURL) == "" {
		a.ProxyURL = "http://127.0.0.1:41987"
	}
	if strings.TrimSpace(a.TorAddr) == "" {
		a.TorAddr = "127.0.0.1:9050"
	}
	if strings.TrimSpace(a.OpenCodeKey) == "" {
		a.OpenCodeKey = "public"
	}
	if a.MaxRetries < 0 {
		a.MaxRetries = 0
	}
	if a.MaxRetries > 10 {
		a.MaxRetries = 10
	}
}

func validateAppConfig(a AppConfig) error {
	if a.EgressMode == "proxy" {
		u, err := url.Parse(strings.TrimSpace(a.ProxyURL))
		if err != nil || u.Scheme == "" || u.Host == "" {
			return fmt.Errorf("proxy URL must be like http://127.0.0.1:41987")
		}
	}
	if a.EgressMode == "tor" {
		if _, _, err := net.SplitHostPort(strings.TrimSpace(a.TorAddr)); err != nil {
			return fmt.Errorf("tor address must be host:port, e.g. 127.0.0.1:9050")
		}
	}
	if a.EgressMode == "pool" && strings.TrimSpace(a.ProxyPool) == "" {
		return fmt.Errorf("proxy pool list is empty in pool mode")
	}
	return nil
}

// buildClient creates an upstream HTTP client for the given egress mode.
// It returns the client and a short description of the effective egress.
func buildClient(a AppConfig) (*http.Client, string, error) {
	tr := &http.Transport{
		DisableCompression:    true,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 0,
	}
	effective := "direct"
	if a.IPv4Only {
		tr.DialContext = ipv4DialContext()
	}
	switch a.EgressMode {
	case "proxy":
		u, err := url.Parse(strings.TrimSpace(a.ProxyURL))
		if err != nil {
			return nil, "", err
		}
		tr.Proxy = http.ProxyURL(u)
		effective = "proxy " + u.String()
	case "tor":
		addr := strings.TrimSpace(a.TorAddr)
		tr.Proxy = nil
		tr.DialContext = socks5DialContext(addr)
		effective = "tor socks5://" + addr
	case "auto":
		if p := detectOpenhopProxy(); p != "" {
			u, err := url.Parse(p)
			if err == nil {
				tr.Proxy = http.ProxyURL(u)
				effective = "proxy " + p
			}
		}
	case "pool":
		// The pool is managed separately on the Server (one client per
		// egress block, rotated on 429). The client here is the
		// direct fallback for models outside the free tier.
		effective = "pool (" + fmt.Sprint(len(strings.Fields(a.ProxyPool))) + " exits)"
	}
	if a.IPv4Only {
		effective += " (ipv4-only)"
	}
	return &http.Client{Transport: tr}, effective, nil
}

// ipv4DialContext returns a DialContext that resolves and dials IPv4 only.
// Used when egress must leave through the v4 stack (e.g. a v4-only router
// rule), so dual-stack hosts do not leak out on IPv6.
func ipv4DialContext() func(ctx context.Context, network, addr string) (net.Conn, error) {
	d := net.Dialer{Timeout: 15 * time.Second}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		if network != "tcp" && network != "tcp4" {
			return nil, fmt.Errorf("ipv4-only: unsupported network %q", network)
		}
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			host = addr
		}
		var ips []net.IP
		if ip := net.ParseIP(host); ip != nil {
			v4 := ip.To4()
			if v4 == nil {
				return nil, fmt.Errorf("ipv4-only: %s is IPv6", host)
			}
			ips = []net.IP{v4}
		} else {
			r := net.Resolver{PreferGo: true}
			ips, err = r.LookupIP(ctx, "ip4", host)
			if err != nil {
				return nil, err
			}
		}
		var last error
		for _, ip := range ips {
			cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			conn, derr := d.DialContext(cctx, "tcp4", net.JoinHostPort(ip.String(), port))
			cancel()
			if derr == nil {
				return conn, nil
			}
			last = derr
		}
		if last == nil {
			last = fmt.Errorf("ipv4-only: no IPv4 address for %s", host)
		}
		return nil, last
	}
}

// socks5DialContext returns a DialContext that tunnels TCP through a SOCKS5
// proxy with no authentication (Tor's default).
func socks5DialContext(proxyAddr string) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		if network != "tcp" && network != "tcp4" && network != "tcp6" {
			return nil, fmt.Errorf("socks5: unsupported network %s", network)
		}
		d := net.Dialer{Timeout: 10 * time.Second}
		conn, err := d.DialContext(ctx, "tcp", proxyAddr)
		if err != nil {
			return nil, err
		}
		if deadline, ok := ctx.Deadline(); ok {
			_ = conn.SetDeadline(deadline)
		} else {
			_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
		}
		if err := socks5Handshake(conn, addr); err != nil {
			conn.Close()
			return nil, err
		}
		_ = conn.SetDeadline(time.Time{})
		return conn, nil
	}
}

func socks5Handshake(conn net.Conn, target string) error {
	if _, err := conn.Write([]byte{0x05, 0x01, 0x00}); err != nil {
		return err
	}
	var resp [2]byte
	if _, err := io.ReadFull(conn, resp[:]); err != nil {
		return err
	}
	if resp[0] != 0x05 || resp[1] != 0x00 {
		return fmt.Errorf("socks5: auth method rejected (%d %d)", resp[0], resp[1])
	}
	host, portStr, err := net.SplitHostPort(target)
	if err != nil {
		return err
	}
	port, err := net.LookupPort("tcp", portStr)
	if err != nil {
		return err
	}
	req := []byte{0x05, 0x01, 0x00}
	if ip := net.ParseIP(host); ip != nil {
		if v4 := ip.To4(); v4 != nil {
			req = append(req, 0x01)
			req = append(req, v4...)
		} else {
			req = append(req, 0x04)
			req = append(req, ip.To16()...)
		}
	} else {
		if len(host) > 255 {
			return errors.New("socks5: hostname too long")
		}
		req = append(req, 0x03, byte(len(host)))
		req = append(req, host...)
	}
	var p [2]byte
	binary.BigEndian.PutUint16(p[:], uint16(port))
	req = append(req, p[:]...)
	if _, err := conn.Write(req); err != nil {
		return err
	}
	var head [4]byte
	if _, err := io.ReadFull(conn, head[:]); err != nil {
		return err
	}
	if head[0] != 0x05 {
		return fmt.Errorf("socks5: bad reply version %d", head[0])
	}
	if head[1] != 0x00 {
		return fmt.Errorf("socks5: connect failed (code %d)", head[1])
	}
	var skip int
	switch head[3] {
	case 0x01:
		skip = 4
	case 0x04:
		skip = 16
	case 0x03:
		var l [1]byte
		if _, err := io.ReadFull(conn, l[:]); err != nil {
			return err
		}
		skip = int(l[0])
	default:
		return fmt.Errorf("socks5: bad address type %d", head[3])
	}
	buf := make([]byte, skip+2)
	_, err = io.ReadFull(conn, buf)
	return err
}

// torNewNYM asks a Tor control port for a fresh circuit.
func torNewNYM() (bool, string) {
	for _, port := range []string{"9051", "9151"} {
		conn, err := net.DialTimeout("tcp", "127.0.0.1:"+port, 1200*time.Millisecond)
		if err != nil {
			continue
		}
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		ok, msg := torControlCommand(conn, "AUTHENTICATE \"\"")
		if ok {
			ok, msg = torControlCommand(conn, "SIGNAL NEWNYM")
		}
		conn.Close()
		if ok {
			return true, "Tor circuit rotated via control port " + port
		}
		return false, "Tor control port " + port + ": " + msg
	}
	return false, "Tor control port 9051/9151 not reachable"
}

func torControlCommand(conn net.Conn, cmd string) (bool, string) {
	if _, err := conn.Write([]byte(cmd + "\r\n")); err != nil {
		return false, err.Error()
	}
	buf := make([]byte, 512)
	n, err := conn.Read(buf)
	if err != nil {
		return false, err.Error()
	}
	line := strings.TrimSpace(string(buf[:n]))
	if strings.HasPrefix(line, "250") {
		return true, line
	}
	return false, line
}

func runWarpCLI(cli string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, cli, args...)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func publicBaseURL(cfg Config) string {
	if b, err := os.ReadFile("tunnel-url.txt"); err == nil {
		if u := strings.TrimSpace(string(b)); u != "" {
			return strings.TrimRight(u, "/")
		}
	}
	if b, err := os.ReadFile(cfg.TunnelConfig); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "- hostname:") {
				host := strings.TrimSpace(strings.TrimPrefix(line, "- hostname:"))
				if host != "" {
					return "https://" + host
				}
			}
		}
	}
	return strings.TrimRight(cfg.PublicURL, "/")
}
