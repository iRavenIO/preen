package agentcheck

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// textFile writes a file in a temp home and gives it as a check would list it.
func textFile(t testing.TB, home, name, text string) File {
	t.Helper()
	p := filepath.Join(home, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(text))
	return File{Kind: "instructions", Path: p, Size: int64(len(text)), SHA256: hex.EncodeToString(sum[:])}
}

func textOf(t testing.TB, text string) string {
	t.Helper()
	home := t.TempDir()
	got, err := Text(context.Background(), textFile(t, home, "AGENTS.md", text), home)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestTextMasksEveryShape(t *testing.T) {
	for _, sh := range secretShapes {
		// At the very start, in the middle and at the very end.
		in := sh.text + "\nplain line\nuse " + sh.text + " now\n" + sh.text
		got := textOf(t, in)
		if g := leaked(got, sh.secret); g != "" {
			t.Errorf("%s: holds %q: %q", sh.name, g, got)
		}
		if strings.Count(got, "\n") != strings.Count(in, "\n") {
			t.Errorf("%s: lines changed: %q", sh.name, got)
		}
	}
}

func TestTextKeepsLinePlaces(t *testing.T) {
	body := []string{"MIIEowIBAAKCAQEA0Zx81QmVb7TnR4c", "KpL9aWd2EfGh5JuYi3oQ9xLm2Vt7Rw", "4Kp8Zn3BcDdEeFfGgHhIiJjKkLlMm12"}
	key := "-----BEGIN RSA PRIVATE KEY-----\r\n" + strings.Join(body, "\r\n") + "\r\n-----END RSA PRIVATE KEY-----"
	in := key + "\r\nfirst\r\n\r\napi_key: |\r\n  Zx81QmVb7TnR4cKpL9aWd2\r\n  EfGh5JuYi3oQ9xLm2Vt7Rw\r\nlast line\r\n" + key
	got := textOf(t, in)
	for _, s := range append(body, "Zx81QmVb7TnR4cKpL9aWd2", "EfGh5JuYi3oQ9xLm2Vt7Rw") {
		if g := leaked(got, s); g != "" {
			t.Errorf("holds %q: %q", g, got)
		}
		// Not even the start of a later line of a secret.
		if s != "Zx81QmVb7TnR4cKpL9aWd2" && strings.Contains(got, s[:4]+"…") {
			t.Errorf("shows the start of %q: %q", s, got)
		}
	}
	lines := strings.Split(got, "\n")
	if len(lines) != strings.Count(in, "\n")+1 {
		t.Fatalf("%d lines: %q", len(lines), got)
	}
	for i, l := range strings.Split(in, "\r\n") {
		if (l == "first" || l == "last line" || l == "") && lines[i] != l {
			t.Errorf("line %d: %q, want %q", i+1, lines[i], l)
		}
	}
}

func TestTextCharacters(t *testing.T) {
	const persian = "\u0645\u06cc\u200c\u0631\u0648\u062f \U0001F468\u200d\U0001F4BB\ttab"
	if got := textOf(t, persian+"\n"); got != persian+"\n" {
		t.Errorf("ordinary writing changed: %q", got)
	}
	got := textOf(t, "\ufeffa\u200bb\u202ec\u2028d\re\x01\xff\n")
	want := "<U+FEFF>a<U+200B>b<U+202E>c<U+2028>d<U+000D>e<U+0001>\ufffd\n"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := textOf(t, ""); got != "" {
		t.Errorf("empty file: %q", got)
	}
}

func TestTextRefusals(t *testing.T) {
	home := t.TempDir()
	ctx := context.Background()
	check := func(name string, f File, want error) {
		t.Helper()
		got, err := Text(ctx, f, home)
		if !errors.Is(err, want) || got != "" {
			t.Errorf("%s: %q, %v, want %v", name, got, err, want)
		}
	}
	f := textFile(t, home, "AGENTS.md", "hello\n")
	for _, k := range []string{"settings", "mcp", "hook", "job", ""} {
		x := f
		x.Kind = k
		check("kind "+k, x, ErrTextKind)
	}
	for _, k := range []string{"memory", "instructions", "prompt", "task"} {
		x := f
		x.Kind = k
		if _, err := Text(ctx, x, home); err != nil {
			t.Errorf("kind %s: %v", k, err)
		}
	}
	x := f
	x.Incomplete = true
	check("cut", x, ErrTextCut)
	x = f
	x.Unreadable = true
	check("unreadable", x, ErrTextUnreadable)
	x = f
	x.SHA256 = strings.Repeat("0", 64)
	check("wrong hash", x, ErrTextChanged)

	textFile(t, home, "AGENTS.md", "changed\n")
	check("changed", f, ErrTextChanged)

	other := textFile(t, home, "other.md", "hello\n")
	if err := os.Remove(f.Path); err != nil {
		t.Fatal(err)
	}
	check("removed", f, ErrTextChanged)
	// The link leads to the same content, and is not followed all the same.
	if err := os.Symlink(other.Path, f.Path); err != nil {
		t.Fatal(err)
	}
	check("link", f, ErrTextChanged)

	sub := textFile(t, home, "sub/AGENTS.md", "hello\n")
	if err := os.Rename(filepath.Join(home, "sub"), filepath.Join(home, "moved")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "moved"), filepath.Join(home, "sub")); err != nil {
		t.Fatal(err)
	}
	check("linked folder", sub, ErrTextChanged)

	big := textFile(t, home, "big.md", strings.Repeat("a", TextLimit+1))
	check("too large", big, ErrTextTooLarge)
	big.Size = 1
	check("grown", big, ErrTextTooLarge)
	full := textFile(t, home, "full.md", strings.Repeat("a\n", TextLimit/2))
	if _, err := Text(ctx, full, home); err != nil {
		t.Errorf("at the limit: %v", err)
	}

	done, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := Text(done, full, home); !errors.Is(err, ErrTextCut) {
		t.Errorf("cancelled: %v", err)
	}
	old := textTime
	t.Cleanup(func() { textTime = old })
	textTime = -time.Second
	check("no time", full, ErrTextCut)
}

// The secrets stand on lines of their own between any two texts.
func FuzzText(f *testing.F) {
	secrets := []string{"ghp_Q9xLm2Vt7Rw4Kp8Zn3BcDd", "AKIAQ9XLM2VT7RW4KP8Z", "sk-proj-Zx81QmVb7TnR4cKpL9aWd2EfGh5JuYi3o"}
	f.Add("notes\n", "more\n")
	f.Add("password: \"", "\"\n")
	f.Add("-----BEGIN RSA PRIVATE KEY-----", "-----END RSA PRIVATE KEY-----")
	f.Add("api_key: |\n  x\r", "\u200c\xff\x00 https://u:")
	f.Fuzz(func(t *testing.T, before, after string) {
		if len(before)+len(after) > 4096 {
			return
		}
		for _, s := range secrets {
			if strings.Contains(before+after, s[len(s)-6:]) {
				return
			}
			in := before + "\n" + s + "\n" + after
			got := textOf(t, in)
			if strings.Count(got, "\n") != strings.Count(in, "\n") {
				t.Errorf("lines: %q gave %q", in, got)
			}
			if g := leaked(got, s); g != "" {
				t.Errorf("%q gave %q, which holds %q", in, got, g)
			}
		}
	})
}
