package main

import (
	"bufio"
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

var trycloudflareRe = regexp.MustCompile(`https://[a-zA-Z0-9-]+\.trycloudflare\.com`)

// runTunnel starts cloudflared for the local server and returns the public URL
// for a quick tunnel ("" for a named token tunnel, whose hostname lives in the
// Cloudflare dashboard). It blocks until the process exits or ctx is cancelled.
func runTunnel(ctx context.Context, cfg Config, localURL, apiKey string) (string, error) {
	args := []string{"tunnel", "--no-autoupdate"}
	if strings.TrimSpace(cfg.TunnelToken) != "" {
		args = append(args, "run", "--token", strings.TrimSpace(cfg.TunnelToken))
		log.Printf("cloudflare named tunnel started (token); use the hostname configured in the Cloudflare dashboard")
	} else if strings.TrimSpace(cfg.TunnelConfig) != "" {
		args = append(args, "--config", strings.TrimSpace(cfg.TunnelConfig), "run")
		log.Printf("cloudflare named tunnel started (config %s)", cfg.TunnelConfig)
	} else {
		args = append(args, "--url", localURL)
	}
	cmd := exec.CommandContext(ctx, cfg.Cloudflared, args...)
	cmd.Env = os.Environ()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("start cloudflared (%s): %w", cfg.Cloudflared, err)
	}

	found := make(chan string, 1)
	scan := func(r *bufio.Scanner) {
		for r.Scan() {
			line := r.Text()
			log.Printf("cloudflared: %s", line)
			if m := trycloudflareRe.FindString(line); m != "" {
				select {
				case found <- m:
				default:
				}
			}
		}
	}
	go scan(bufio.NewScanner(stdout))
	go scan(bufio.NewScanner(stderr))

	waitErr := make(chan error, 1)
	go func() { waitErr <- cmd.Wait() }()

	if strings.TrimSpace(cfg.TunnelToken) != "" || strings.TrimSpace(cfg.TunnelConfig) != "" {
		err = <-waitErr
		if ctx.Err() != nil {
			return "", nil
		}
		if err != nil {
			return "", fmt.Errorf("cloudflared exited: %w", err)
		}
		return "", nil
	}

	urlCh := make(chan string, 1)
	go func() {
		select {
		case u := <-found:
			_ = os.WriteFile("tunnel-url.txt", []byte(u+"\n"), 0o644)
			urlCh <- u
		case <-ctx.Done():
			urlCh <- ""
		case <-time.After(90 * time.Second):
			urlCh <- ""
		}
	}()

	publicURL := ""
	select {
	case publicURL = <-urlCh:
	case err := <-waitErr:
		if err != nil {
			return "", fmt.Errorf("cloudflared exited: %w", err)
		}
		return "", nil
	}
	if publicURL != "" {
		log.Printf("cloudflare quick tunnel: %s", publicURL)
	}
	err = <-waitErr
	if ctx.Err() != nil {
		return publicURL, nil
	}
	if err != nil {
		return publicURL, fmt.Errorf("cloudflared exited: %w", err)
	}
	return publicURL, nil
}
