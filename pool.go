package main

// pool.go: egress proxy pool for mode "pool" — use it anywhere.
//
// A pool is a list of HTTP/HTTPS/SOCKS5 exit proxies (local WARP MASQUE
// lane, residential, VPS WARP, Tor). One proxy = one egress block = its own
// daily free-tier budget. On 429 the gateway advances to the next proxy,
// which changes the egress block without touching the local host's network.

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// buildEgressPool returns a pool for an AppConfig in pool mode, or nil.
func buildEgressPool(a AppConfig) (*EgressPool, error) {
	if a.EgressMode != "pool" {
		return nil, nil
	}
	return newEgressPool(a.ProxyPool)
}

type EgressPool struct {
	mu      sync.Mutex
	urls    []string
	clients []*http.Client
	idx     int
}

// newEgressPool parses a whitespace/newline-separated proxy list. Accepted
// forms: http(s):// URLs, "socks5://host:port", and bare "host:port"
// (treated as SOCKS5).
func newEgressPool(raw string) (*EgressPool, error) {
	var entries []string
	for _, p := range strings.Fields(strings.ReplaceAll(raw, "\n", " ")) {
		if p = strings.TrimSpace(p); p != "" {
			entries = append(entries, p)
		}
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("proxy pool is empty")
	}
	p := &EgressPool{urls: entries}
	for _, e := range entries {
		c, err := poolClient(e)
		if err != nil {
			return nil, fmt.Errorf("pool proxy %q: %w", e, err)
		}
		p.clients = append(p.clients, c)
	}
	return p, nil
}

func poolClient(proxy string) (*http.Client, error) {
	tr := &http.Transport{
		DisableCompression:    true,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 0,
	}
	switch {
	case strings.HasPrefix(proxy, "socks5://"), strings.HasPrefix(proxy, "socks5h://"):
		addr := strings.TrimPrefix(proxy, "socks5h://")
		addr = strings.TrimPrefix(addr, "socks5://")
		tr.DialContext = socks5DialContext(addr)
	default:
		if !strings.Contains(proxy, "://") {
			proxy = "http://" + proxy
		}
		u, err := url.Parse(proxy)
		if err != nil {
			return nil, err
		}
		tr.Proxy = http.ProxyURL(u)
	}
	return &http.Client{Transport: tr}, nil
}

// Current returns the active pool client.
func (p *EgressPool) Current() *http.Client {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.clients) == 0 {
		return nil
	}
	return p.clients[p.idx%len(p.clients)]
}

// Rotate advances to the next proxy and closes idle connections so the next
// request re-dials on the new egress. Returns the newly active proxy string.
func (p *EgressPool) Rotate() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.clients) == 0 {
		return ""
	}
	for _, c := range p.clients {
		if tr, ok := c.Transport.(*http.Transport); ok {
			tr.CloseIdleConnections()
		}
	}
	p.idx = (p.idx + 1) % len(p.clients)
	return p.urls[p.idx]
}

// Active reports the currently active proxy.
func (p *EgressPool) Active() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.urls) == 0 {
		return ""
	}
	return p.urls[p.idx%len(p.urls)]
}

// List returns a copy of the pool entries.
func (p *EgressPool) List() []string {
	out := make([]string, len(p.urls))
	copy(out, p.urls)
	return out
}

// CloseIdle closes idle connections on every pool client.
func (p *EgressPool) CloseIdle() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range p.clients {
		if tr, ok := c.Transport.(*http.Transport); ok {
			tr.CloseIdleConnections()
		}
	}
}
