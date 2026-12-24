package main

// egress.go: per-egress-block free-tier quota ledger + sticky sessions.
//
// The upstream meter is keyed on the egress block (IPv6 /64, IPv4 address),
// not the literal address, and resets daily at 00:00 UTC. A block that
// answered a 429 FreeUsageLimitError is parked until its Retry-After (or the
// daily reset) so the gateway never re-hammers an exhausted block. Each block
// keeps one canonical session id for prompt-cache affinity; the id is
// re-minted when the block changes, because upstream ties sessions to block
// risk bookkeeping.

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)
const ledgerFile = "pan-ledger.json"

type ledgerEntry struct {
	Spent   bool      `json:"spent"`
	Resume  time.Time `json:"resume"`
	Session string    `json:"session"`
}

type ledgerState struct {
	mu      sync.Mutex
	utcDate string
	blocks  map[string]ledgerEntry
}

func loadLedger() *ledgerState {
	ls := &ledgerState{utcDate: time.Now().UTC().Format("2006-01-02"), blocks: map[string]ledgerEntry{}}
	if b, err := os.ReadFile(ledgerFile); err == nil {
		var in struct {
			UTCDate string                 `json:"utcDate"`
			Blocks  map[string]ledgerEntry `json:"blocks"`
		}
		if json.Unmarshal(b, &in) == nil && in.UTCDate == ls.utcDate && in.Blocks != nil {
			ls.blocks = in.Blocks
		}
		// entries from a previous UTC day start unspent: the daily reset.
	}
	return ls
}

func (ls *ledgerState) save() {
	if ls.blocks == nil {
		return
	}
	b, _ := json.MarshalIndent(map[string]any{"utcDate": ls.utcDate, "blocks": ls.blocks}, "", "  ")
	_ = os.WriteFile(ledgerFile, b, 0o644)
}

func (ls *ledgerState) dayRoll(now time.Time) {
	today := now.UTC().Format("2006-01-02")
	if today != ls.utcDate {
		ls.utcDate = today
		ls.blocks = map[string]ledgerEntry{}
	}
}

// sessionFor returns the sticky session id for block. ok=false means the
// block is parked in a 429 cooldown: the caller should rotate egress first.
func (ls *ledgerState) sessionFor(block string, now time.Time) (string, bool) {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	ls.dayRoll(now)
	e, ok := ls.blocks[block]
	if !ok {
		e = ledgerEntry{Session: descendingSessionID(now)}
		ls.blocks[block] = e
		ls.save()
	}
	if e.Spent && now.Before(e.Resume) {
		return "", false
	}
	return e.Session, true
}

// noteSpent parks a block after a 429 FreeUsageLimitError.
func (ls *ledgerState) noteSpent(block string, now time.Time, retryAfter time.Duration) {
	if block == "" {
		return
	}
	ls.mu.Lock()
	defer ls.mu.Unlock()
	e := ls.blocks[block]
	e.Spent = true
	if retryAfter > 0 {
		e.Resume = now.Add(retryAfter)
	} else {
		e.Resume = nextMidnightUTC(now)
	}
	ls.blocks[block] = e
	ls.save()
}

func (ls *ledgerState) stats() map[string]any {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	total, spent := 0, 0
	for _, e := range ls.blocks {
		total++
		if e.Spent {
			spent++
		}
	}
	return map[string]any{
		"utcDate":  ls.utcDate,
		"blocks":   total,
		"spent":    spent,
		"resetUtc": nextMidnightUTC(time.Now()).UTC().Format(time.RFC3339),
	}
}


func (s *Server) ledgerStats(ctx context.Context) map[string]any {
	if s.ledger == nil {
		return map[string]any{"enabled": false}
	}
	out := s.ledger.stats()
	out["enabled"] = true
	out["currentBlock"] = s.currentBlock(ctx)
	return out
}
// currentBlock returns the quota key for the active egress. In pool mode the
// key is the active exit itself (deterministic, no IP probe): one exit is one
// block. Otherwise it masks the live egress IP (IPv6 /64, IPv4 /32).
func (s *Server) currentBlock(ctx context.Context) string {
	if p := s.getPool(); p != nil {
		if a := p.Active(); a != "" {
			return "pool:" + a
		}
	}
	s.mu.Lock()
	cached, at := s.ipCache, s.ipAt
	s.mu.Unlock()
	if !at.IsZero() && time.Since(at) < 8*time.Second {
		return quotaBlock(cached.IP)
	}
	return quotaBlock(s.currentIP(ctx).IP)
}

// quotaBlock derives the upstream quota key from an egress IP string: IPv6
// keys on the /64 prefix, IPv4 on the address.
func quotaBlock(ip string) string {
	ip = strings.TrimSpace(ip)
	if ip == "" {
		return "unknown"
	}
	parsed := net.ParseIP(ip)
	if parsed == nil {
		return ip
	}
	if v4 := parsed.To4(); v4 != nil {
		return "v4/" + v4.String()
	}
	v6 := parsed.To16()
	if v6 == nil {
		return ip
	}
	return "v6/" + hex.EncodeToString(v6[:8])
}

func nextMidnightUTC(now time.Time) time.Time {
	return now.UTC().Truncate(24 * time.Hour).Add(24 * time.Hour)
}

// retryAfterDuration reads the upstream Retry-After header, in seconds.
func retryAfterDuration(h http.Header) time.Duration {
	sec, err := strconv.Atoi(h.Get("Retry-After"))
	if err != nil {
		return 0
	}
	return time.Duration(sec) * time.Second
}
