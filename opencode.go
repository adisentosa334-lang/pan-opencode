package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

type authProvider struct {
	ID     string `json:"id"`
	Type   string `json:"type"`
	Key    string `json:"-"`
	Mask   string `json:"mask"`
	HasKey bool   `json:"hasKey"`
}

func findOpenCodeCLI() string {
	candidates := []string{}
	if appData := os.Getenv("APPDATA"); appData != "" {
		candidates = append(candidates, filepath.Join(appData, "npm", "opencode.cmd"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates,
			filepath.Join(home, ".opencode", "bin", "opencode.exe"),
			filepath.Join(home, ".local", "bin", "opencode"),
			filepath.Join(home, ".bun", "bin", "opencode.exe"),
			filepath.Join(home, ".npm-global", "bin", "opencode"),
		)
	}
	if p, err := exec.LookPath("opencode"); err == nil {
		candidates = append(candidates, p)
	}
	for _, p := range candidates {
		if p == "" {
			continue
		}
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

func runOpenCodeCLI(cli string, args ...string) (string, error) {
	if cli == "" {
		return "", errors.New("opencode CLI not found")
	}
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" && (strings.HasSuffix(strings.ToLower(cli), ".cmd") || strings.HasSuffix(strings.ToLower(cli), ".bat")) {
		full := append([]string{"/c", cli}, args...)
		cmd = exec.Command("cmd.exe", full...)
	} else {
		cmd = exec.Command(cli, args...)
	}
	type result struct {
		out []byte
		err error
	}
	ch := make(chan result, 1)
	go func() {
		out, err := cmd.CombinedOutput()
		ch <- result{out, err}
	}()
	select {
	case r := <-ch:
		return strings.TrimSpace(string(r.out)), r.err
	case <-time.After(6 * time.Second):
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		return "", errors.New("opencode CLI timed out")
	}
}

func openCodeCLIVersion(cli string) string {
	if cli == "" {
		return ""
	}
	out, err := runOpenCodeCLI(cli, "--version")
	if err != nil && out == "" {
		return ""
	}
	return firstLine(out)
}

func firstLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			return line
		}
	}
	return ""
}

func openCodeAuthFile() string {
	if home, err := os.UserHomeDir(); err == nil {
		for _, p := range []string{
			filepath.Join(home, ".local", "share", "opencode", "auth.json"),
			filepath.Join(home, ".config", "opencode", "auth.json"),
		} {
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p
			}
		}
	}
	if appData := os.Getenv("APPDATA"); appData != "" {
		p := filepath.Join(appData, "opencode", "auth.json")
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

func maskKey(k string) string {
	k = strings.TrimSpace(k)
	if len(k) <= 10 {
		if k == "" {
			return ""
		}
		return "****"
	}
	return k[:6] + "..." + k[len(k)-4:]
}

func loadOpenCodeAuth(path string) (map[string]authProvider, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var raw map[string]map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, err
	}
	out := make(map[string]authProvider, len(raw))
	for id, entry := range raw {
		p := authProvider{ID: id}
		if t, ok := entry["type"].(string); ok {
			p.Type = t
		}
		for _, field := range []string{"key", "apiKey", "access"} {
			if v, ok := entry[field].(string); ok && v != "" {
				p.Key = v
				break
			}
		}
		p.HasKey = p.Key != ""
		p.Mask = maskKey(p.Key)
		out[id] = p
	}
	return out, nil
}

// importOpenCodeKey copies the API key OpenCode CLI already stored into the
// gateway config text. Returns the key and its provider id.
func importOpenCodeKey() (string, string, error) {
	path := openCodeAuthFile()
	if path == "" {
		return "", "", errors.New("OpenCode auth.json not found; run: opencode auth login -p opencode")
	}
	providers, err := loadOpenCodeAuth(path)
	if err != nil {
		return "", "", err
	}
	if p, ok := providers["opencode"]; ok && p.Key != "" {
		return p.Key, p.ID, nil
	}
	for _, p := range providers {
		if p.Key != "" {
			return p.Key, p.ID, nil
		}
	}
	return "", "", errors.New("no API key found in " + path)
}

func openCodeLoginCommand(cli string) string {
	if cli == "" {
		return "opencode auth login -p opencode"
	}
	if strings.HasSuffix(strings.ToLower(cli), ".cmd") || strings.HasSuffix(strings.ToLower(cli), ".bat") {
		return fmt.Sprintf("%q auth login -p opencode", cli)
	}
	return fmt.Sprintf("%q auth login -p opencode", cli)
}
