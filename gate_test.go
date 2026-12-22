package main

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestEnsureGateShapeChatLane(t *testing.T) {
	in := `{
		"model": "glm-5.3-flash-free",
		"messages": [
			{"role": "user", "content": "hi"}
		]
	}`
	out := ensureGateShape([]byte(in), false)
	var root map[string]any
	if err := json.Unmarshal(out, &root); err != nil {
		t.Fatal(err)
	}
	if root["stream"] != true {
		t.Error("stream not forced true")
	}
	tools, _ := root["tools"].([]any)
	names := map[string]bool{}
	for _, tw := range tools {
		tm := tw.(map[string]any)
		if fn, ok := tm["function"].(map[string]any); ok {
			names[fn["name"].(string)] = true
		}
	}
	if !names["bash"] || !names["read"] {
		t.Errorf("missing gate tools, got %v", names)
	}
	msgs := root["messages"].([]any)
	first := msgs[0].(map[string]any)
	if first["role"] != "system" {
		t.Fatalf("first message role = %v, want system", first["role"])
	}
	text, _ := first["content"].(string)
	if !strings.Contains(text, "<env>") || !strings.Contains(text, "Working directory:") {
		t.Errorf("system message lacks env block: %q", text)
	}
}

func TestEnsureGateShapeResponsesLane(t *testing.T) {
	in := `{"model":"big-pickle","input":[{"role":"user","content":"hi"}]}`
	out := ensureGateShape([]byte(in), true)
	var root map[string]any
	if err := json.Unmarshal(out, &root); err != nil {
		t.Fatal(err)
	}
	tools, _ := root["tools"].([]any)
	flat := false
	for _, tw := range tools {
		if _, ok := tw.(map[string]any)["name"]; ok {
			flat = true
		}
	}
	if !flat {
		t.Error("responses lane tools are not in flat shape")
	}
	ins, _ := root["instructions"].(string)
	if !strings.Contains(ins, "<env>") {
		t.Error("instructions lacks env block")
	}
}

func TestEnsureGateShapeKeepsClientTools(t *testing.T) {
	in := `{"model":"x","stream":false,"messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"read","parameters":{}}}]}`
	out := ensureGateShape([]byte(in), false)
	var root map[string]any
	_ = json.Unmarshal(out, &root)
	tools := root["tools"].([]any)
	if len(tools) != 2 {
		t.Fatalf("tools count = %d, want 2 (read kept, bash added)", len(tools))
	}
}

func TestDescendingSessionIDShape(t *testing.T) {
	id := descendingSessionID(time.Now())
	want := regexp.MustCompile(`^ses_[0-9a-f]{12}[0-9A-Za-z]{14}$`)
	if !want.MatchString(id) {
		t.Fatalf("session id %q does not match canonical shape", id)
	}
	// descending ids end in "ffe" (counter 1)
	if !strings.HasSuffix(id[4:16], "ffe") {
		t.Fatalf("session id time part %q does not end in ffe", id[4:16])
	}
	// two ids in the same run differ (random tail)
	if descendingSessionID(time.Now()) == descendingSessionID(time.Now()) {
		t.Error("session ids are not varying within a run")
	}
}

func TestLedgerParksSpentBlock(t *testing.T) {
	ls := &ledgerState{utcDate: time.Now().UTC().Format("2006-01-02"), blocks: map[string]ledgerEntry{}}
	now := time.Now()
	sess, ok := ls.sessionFor("v4/1.2.3.4", now)
	if !ok || sess == "" {
		t.Fatal("fresh block must be usable")
	}
	ls.noteSpent("v4/1.2.3.4", now, 30*time.Second)
	if _, ok := ls.sessionFor("v4/1.2.3.4", now.Add(time.Second)); ok {
		t.Error("spent block must stay parked during cooldown")
	}
	if _, ok := ls.sessionFor("v4/1.2.3.4", now.Add(31*time.Second)); !ok {
		t.Error("block must be usable again after cooldown")
	}
}

func TestLedgerDailyReset(t *testing.T) {
	ls := &ledgerState{utcDate: time.Now().UTC().Format("2006-01-02"), blocks: map[string]ledgerEntry{}}
	now := time.Now()
	ls.noteSpent("v6/abcd", now, 24*time.Hour)
	ls.utcDate = "1999-01-01" // force dayRoll on next call
	if _, ok := ls.sessionFor("v6/abcd", now.Add(25*time.Hour)); !ok {
		t.Error("spent block must reset after a new UTC day")
	}
}
