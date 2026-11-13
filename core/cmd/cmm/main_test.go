package main

import (
	"bytes"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestRun(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		code       int
		stdout     string
		stderrFull bool
	}{
		{"version", []string{"version"}, 0, "cmm dev\n", false},
		{"flag", []string{"--version"}, 0, "cmm dev\n", false},
		{"no args", nil, 2, "", true},
		{"unknown", []string{"bogus"}, 2, "", true},
		{"extra arg", []string{"version", "x"}, 2, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out, errb bytes.Buffer
			code := run(tt.args, &out, &errb)
			if code != tt.code {
				t.Errorf("exit code = %d, want %d", code, tt.code)
			}
			if out.String() != tt.stdout {
				t.Errorf("stdout = %q, want %q", out.String(), tt.stdout)
			}
			if tt.stderrFull != (errb.Len() > 0) {
				t.Errorf("stderr = %q, usage expected: %v", errb.String(), tt.stderrFull)
			}
		})
	}
}

func TestBinaryVersion(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "cmm")
	build := exec.Command("go", "build", "-ldflags", "-X main.version=v9.9.9-test", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	out, err := exec.Command(bin, "version").Output()
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if want := "cmm v9.9.9-test\n"; string(out) != want {
		t.Errorf("output = %q, want %q", out, want)
	}
}
