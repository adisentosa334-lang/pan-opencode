package main

import (
	"context"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Rotator changes the egress IP after an upstream free-limit answer.
type Rotator struct {
	Cmd     string
	WarpCLI string
	Mode    string // current egress mode; "tor" rotates the Tor circuit
	Hook    func(reason string) bool // tests only
	mu      sync.Mutex
}

// Rotate changes the egress IP and reports whether a rotation actually happened.
func (rt *Rotator) Rotate(ctx context.Context, reason string) bool {
	if rt == nil {
		return false
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.Hook != nil {
		return rt.Hook(reason)
	}
	log.Printf("rotating egress (%s)", reason)
	rotated := false
	switch {
	case strings.TrimSpace(rt.Cmd) != "":
		if err := runShell(ctx, rt.Cmd, 90*time.Second); err != nil {
			log.Printf("rotate command failed: %v", err)
		} else {
			rotated = true
		}
	case rt.Mode == "tor":
		ok, msg := torNewNYM()
		log.Printf("tor rotate: %s", msg)
		rotated = ok
	case rt.Mode == "auto" && rt.WarpCLI != "":
		// WARP auto-hop only makes sense in auto mode (openhop proxy in front).
		// In direct/pool/tor the user chose that egress on purpose; never flip
		// WARP on behind their back.
		rotated = rt.hopWarp(ctx)
	}
	if !rotated {
		log.Printf("no rotator available (set a rotate command, or use Tor/auto mode)")
		return false
	}
	bumpOpenhopEpoch()
	return true
}

func runShell(ctx context.Context, cmdline string, timeout time.Duration) error {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(cctx, "cmd.exe", "/c", cmdline)
	} else {
		cmd = exec.CommandContext(cctx, "sh", "-c", cmdline)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return &cmdError{err: err, out: strings.TrimSpace(string(out))}
	}
	return nil
}

type cmdError struct {
	err error
	out string
}

func (e *cmdError) Error() string {
	if e.out == "" {
		return e.err.Error()
	}
	return e.err.Error() + ": " + e.out
}

func (rt *Rotator) warp(ctx context.Context, args ...string) error {
	cctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, rt.WarpCLI, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		log.Printf("warp-cli %s: %v (%s)", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return err
}

func (rt *Rotator) hopWarp(ctx context.Context) bool {
	// Same gentle rotation openhop's hop_once uses: new keys + endpoint reset, then reconnect.
	if err := rt.warp(ctx, "tunnel", "rotate-keys"); err != nil {
		return false // daemon down or WARP missing: do not waste time waiting
	}
	_ = rt.warp(ctx, "tunnel", "endpoint", "reset")
	_ = rt.warp(ctx, "disconnect")
	time.Sleep(time.Second)
	if err := rt.warp(ctx, "connect"); err != nil {
		return false
	}
	for range 20 {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(time.Second):
		}
		cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		cmd := exec.CommandContext(cctx, rt.WarpCLI, "status")
		out, err := cmd.CombinedOutput()
		cancel()
		low := strings.ToLower(string(out))
		if err == nil && strings.Contains(low, "connected") && !strings.Contains(low, "disconnected") {
			return true
		}
	}
	log.Printf("warp-cli: tunnel did not report Connected in time")
	return false
}

// bumpOpenhopEpoch touches openhop's egress epoch file so its local proxy drops
// open tunnels opened on the old IP.
func bumpOpenhopEpoch() {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		if home, err := os.UserHomeDir(); err == nil {
			base = filepath.Join(home, ".local", "share")
		}
	}
	dir := filepath.Join(base, "openhop", "lane")
	if _, err := os.Stat(dir); err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(dir, "egress_epoch"), []byte(time.Now().Format(time.RFC3339Nano)), 0o644)
}
