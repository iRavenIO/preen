package datafile

import (
	"crypto/ed25519"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAgentRulesLoadAndRefusals(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(nil)
	_, other, _ := ed25519.GenerateKey(nil)
	body, err := os.ReadFile("../../data/agent-rules.json")
	if err != nil {
		t.Fatal(err)
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sign := func(kind, min string, b []byte, k ed25519.PrivateKey) []byte {
		raw, err := EncodeRaw(Header{Kind: kind, Version: 7, Created: time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC), MinPreen: min}, b, k)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	file := filepath.Join(dir, "agent-rules.pdat")
	load := func(raw []byte) (int, int, int64, error) {
		if err := os.WriteFile(file, raw, 0o644); err != nil {
			t.Fatal(err)
		}
		d, v, err := loadAgentRules(Places{BuiltIn: file}, "0.3.0", pub)
		return len(d.Rules), len(d.Places), v, err
	}
	good := sign(AgentRulesKind, "0.3.0", body, key)
	rules, places, v, err := load(good)
	if err != nil || rules == 0 || places == 0 || v != 7 {
		t.Fatalf("%d %d %d %v", rules, places, v, err)
	}
	secret := []byte(strings.Replace(string(body), `".codex/AGENTS.md"`, `".ssh/config"`, 1))
	for name, c := range map[string]struct {
		raw  []byte
		want error
	}{
		"wrong signature": {sign(AgentRulesKind, "0.3.0", body, other), ErrBadSignature},
		"wrong kind":      {sign(GeoIPKind, "0.3.0", body, key), ErrWrongKind},
		"too new":         {sign(AgentRulesKind, "99.0.0", body, key), ErrTooNew},
		"cut short":       {good[:len(good)-9], ErrBadFormat},
		"secret place":    {sign(AgentRulesKind, "0.3.0", secret, key), ErrBadEntry},
	} {
		n, m, _, err := load(c.raw)
		if err == nil || n != 0 || m != 0 || !strings.Contains(err.Error(), "missing or not usable") {
			t.Errorf("%s: loaded %d rules, %v", name, n, err)
		}
		// An update that is refused gives the reason by name.
		if _, err := install(Places{Slot: filepath.Join(dir, "slot")}, AgentRulesKind, "0.3.0", file, AgentRulesSpec, pub); !errors.Is(err, c.want) {
			t.Errorf("%s: install said %v", name, err)
		}
	}
	if _, _, err := loadAgentRules(Places{}, "0.3.0", pub); !errors.Is(err, ErrNoData) {
		t.Errorf("no file: %v", err)
	}
}
