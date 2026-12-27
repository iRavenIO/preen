package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/datafile"
)

func TestBuildAgentRules(t *testing.T) {
	e := newEnv(t)
	out := filepath.Join(e.dir, "agent-rules.pdat")
	build := func(seed, rules string) (int, string, string) {
		return e.run(seed, "build", "--kind", "agent-rules", "--version", "5", "--min-preen", "0.3.0", "--rules", rules, "--out", out)
	}
	const source = "../../../data/agent-rules.json"
	bad := filepath.Join(e.dir, "bad.json")
	if err := os.WriteFile(bad, []byte(`{"version":1,"rules":[{"id":"a","kind":"k","severity":"low","reason":"r","literal":"x"}],"places":[{"root":"home","agent":"Codex","kind":"mcp","pattern":".aws/x"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := build(e.seed, bad); code == 0 {
		t.Fatal("built a file with a secret place")
	}
	if code, _, _ := build(newEnv(t).seed, source); code == 0 {
		t.Fatal("built with another key")
	}
	if _, err := os.Lstat(out); err == nil {
		t.Fatal("a refused build left a file")
	}
	code, stdout, stderr := build(e.seed, source)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if strings.Contains(stdout+stderr, strings.TrimSpace(e.seed)) {
		t.Fatal("the seed was printed")
	}
	raw, err := datafile.ReadSource(out)
	if err != nil {
		t.Fatal(err)
	}
	h, body, err := datafile.DecodeRaw(raw, datafile.AgentRulesKind, e.pub, "v0.3.0")
	if err != nil || h.Version != 5 {
		t.Fatalf("%+v %v", h, err)
	}
	if d, err := datafile.DecodeAgentRules(body); err != nil || len(d.Rules) == 0 || len(d.Places) == 0 {
		t.Fatal(err)
	}
	if code, stdout, stderr = e.run("", "verify", out, "--kind", "agent-rules"); code != 0 || !strings.Contains(stdout, "rules: ") {
		t.Fatalf("verify: %d %s %s", code, stdout, stderr)
	}
}
