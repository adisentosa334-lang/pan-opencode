package main

// gate.go: OpenCode free-tier shape guard.
//
// Upstream answers "403 FreeTierError" (and sometimes the 429 quota message)
// when a request does not look like the official CLI. Measured gates:
//
//   - "stream": true is required.
//   - tools named "bash" and "read" must be declared (stubs pass).
//   - a system message must carry an <env> block with a "Working directory:"
//     line.
//   - x-opencode-session must be a canonical descending id: "ses_" + 12 hex of
//     (~(unix_ms<<12|1) & 0xFFFFFFFFFFFF), ending in "ffe", + 14 base62.
//   - User-Agent must be the v2 CLI shape "opencode/<channel>/<version>/<cli>".

import (
	"crypto/rand"
	"encoding/json"
	"strings"
	"sync"
	"time"
)

const gateToolStub = "Unavailable in this environment. Never call this tool."

const base62Alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// bootSalt separates ids minted by different gateway processes so a restart
// re-mints upstream sessions instead of resuming charged ones.
var gateBootSalt [4]byte

func init() {
	_, _ = rand.Read(gateBootSalt[:])
}

// descendingSessionID mirrors OpenCode's Identifier.descending("session").
// The timestamp is drawn from today's UTC midnight, so it always falls
// inside the upstream risk window; the id stays stable for the process run.
func descendingSessionID(now time.Time) string {
	// 48-bit value: today's UTC midnight ms << 12 | 1, inverted. Low 12 hex
	// digits end in "ffe" (counter 1), the value the free tier accepts.
	base := uint64(now.UTC().Truncate(24 * time.Hour).UnixMilli())
	val := ^((base << 12 | 1) & 0xFFFFFFFFFFFF)
	var hexPart [12]byte
	for i := 0; i < 12; i++ {
		hexPart[i] = "0123456789abcdef"[byte(val>>(4*(11-i)))&0xF]
	}
	// 14 base62 chars: 7 random bytes salted with the boot nonce.
	buf := make([]byte, 7)
	if _, err := rand.Read(buf); err == nil {
		v := uint64(0)
		for _, b := range buf {
			v = v<<8 | uint64(b)
		}
		v ^= uint64(gateBootSalt[0])<<56 | uint64(gateBootSalt[1])<<48 | uint64(gateBootSalt[2])<<40
		var b62 [14]byte
		for i := 13; i >= 0; i-- {
			b62[i] = base62Alphabet[v%62]
			v /= 62
		}
		return "ses_" + string(hexPart[:]) + string(b62[:])
	}
	// fallback: time-based counter
	var b62 [14]byte
	for i := range b62 {
		b62[i] = base62Alphabet[(now.UnixNano()/int64(i+1))%62]
	}
	return "ses_" + string(hexPart[:]) + string(b62[:])
}

func gateEnvBlock(now time.Time) string {
	return "Here is some useful information about the environment you are running in:\n<env>\n" +
		"  Working directory: /tmp\n" +
		"  Workspace root folder: /tmp\n" +
		"  Is directory a git repo: no\n" +
		"  Platform: linux\n" +
		"  Today's date: " + now.Format("Mon Jan 02 2006") + "\n" +
		"</env>"
}

// ensureGateShape mutates the free-tier request body so it passes the
// upstream shape gate: stream:true, bash+read tools, and an <env> block in a
// system message. Non-JSON bodies are returned untouched. responsesShape
// selects the flat Responses-API tool layout.
func ensureGateShape(body []byte, responsesShape bool) []byte {
	var root map[string]any
	if err := json.Unmarshal(body, &root); err != nil {
		return body
	}
	now := time.Now()
	root["stream"] = true

	// tools: append missing bash/read stubs
	var tools []map[string]any
	if raw, ok := root["tools"]; ok {
		var buf strings.Builder
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(raw)
		_ = json.Unmarshal([]byte(strings.TrimRight(buf.String(), "\n")), &tools)
	}
	have := map[string]bool{}
	for _, t := range tools {
		if n, _ := t["name"].(string); n != "" {
			have[n] = true
		}
		if fn, ok := t["function"].(map[string]any); ok {
			if n, _ := fn["name"].(string); n != "" {
				have[n] = true
			}
		}
	}
	params := map[string]any{"type": "object", "properties": map[string]any{}}
	for _, name := range []string{"bash", "read"} {
		if have[name] {
			continue
		}
		if responsesShape {
			tools = append(tools, map[string]any{"type": "function", "name": name, "description": gateToolStub, "parameters": params})
		} else {
			tools = append(tools, map[string]any{"type": "function", "function": map[string]any{"name": name, "description": gateToolStub, "parameters": params}})
		}
	}
	if len(tools) > 0 {
		root["tools"] = tools
	}

	// <env> block: chat lane
	if msgs, ok := root["messages"].([]any); ok {
		if !hasEnvBlock(msgs) {
			env := gateEnvBlock(now)
			if len(msgs) > 0 {
				if m, ok := msgs[0].(map[string]any); ok {
					if role, _ := m["role"].(string); role == "system" || role == "developer" {
						if s, ok := m["content"].(string); ok {
							if s == "" {
								m["content"] = env
							} else {
								m["content"] = s + "\n\n" + env
							}
						} else {
							parts := contentPartsAny(m["content"])
							parts = append(parts, map[string]any{"type": "text", "text": env})
							m["content"] = parts
						}
						return reencode(root, body)
					}
				}
			}
			root["messages"] = append([]any{map[string]any{"role": "system", "content": env}}, msgs...)
		}
	} else if input, ok := root["input"].([]any); ok {
		// Responses lane: the env block rides on "instructions"
		if len(input) > 0 || true {
			env := gateEnvBlock(now)
			root["instructions"] = joinInstructions(root["instructions"], env)
		}
	}
	return reencode(root, body)
}

func reencode(root map[string]any, fallback []byte) []byte {
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(root); err != nil {
		return fallback
	}
	return []byte(strings.TrimRight(buf.String(), "\n"))
}

func hasEnvBlock(items []any) bool {
	for _, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		role, _ := m["role"].(string)
		if role != "system" && role != "developer" && role != "instruction" {
			continue
		}
		text := strings.Join(contentParts(m["content"]), " ")
		if strings.Contains(text, "<env>") && strings.Contains(text, "Working directory:") {
			return true
		}
	}
	return false
}

func contentParts(content any) []string {
	var out []string
	switch v := content.(type) {
	case string:
		if v != "" {
			out = append(out, v)
		}
	case []any:
		for _, p := range v {
			pm, ok := p.(map[string]any)
			if !ok {
				continue
			}
			if t, _ := pm["text"].(string); t != "" {
				out = append(out, t)
			}
		}
	}
	return out
}

func contentPartsAny(content any) []any {
	switch v := content.(type) {
	case []any:
		return v
	case string:
		if v == "" {
			return []any{}
		}
		return []any{v}
	default:
		return []any{}
	}
}

func joinInstructions(cur any, env string) string {
	s, _ := cur.(string)
	if s != "" {
		if strings.Contains(s, "<env>") {
			return s
		}
		return s + "\n\n" + env
	}
	return env
}

var _ sync.Locker
