package scan

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// FuzzScanFile feeds arbitrary bytes to the file reader and the rules through
// a whole scan of one file. It must not panic or hang, and a file that holds
// nothing a rule names must give no finding.
func FuzzScanFile(f *testing.F) {
	f.Add(macho("seed"))
	f.Add([]byte("#!/bin/sh\necho x\n"))
	f.Add([]byte("\xca\xfe\xba\xbe"))
	f.Add([]byte{})
	r, err := filepath.EvalSymlinks(f.TempDir())
	if err != nil {
		f.Fatal(err)
	}
	dl := filepath.Join(r, testHome, "Downloads")
	if err := os.MkdirAll(dl, 0o755); err != nil {
		f.Fatal(err)
	}
	empty := f.TempDir()
	f.Fuzz(func(t *testing.T, b []byte) {
		if err := os.WriteFile(filepath.Join(dl, "x"), b, 0o755); err != nil {
			t.Fatal(err)
		}
		res, err := run(context.Background(), Options{Home: testHome}, seams{
			Root: r, PreenEntries: nil2(), XProtectDir: empty, SkipPersistence: true,
			Processes: func() ([]Proc, int, error) { return nil, 0, nil },
			Signer:    signs{"x": valid}.signer(),
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Findings) != 0 {
			t.Fatalf("a finding without a rule: %+v", res.Findings)
		}
	})
}
