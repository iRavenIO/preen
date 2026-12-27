//go:build preentest

package paths

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestBrowserChannelFoldersAreProtected(t *testing.T) {
	home := fakeHome(t)
	support := filepath.Join(home, "Library/Application Support")
	channels := []string{
		"Google/Chrome", "Google/Chrome Beta", "Google/Chrome Dev", "Google/Chrome Canary",
		"Microsoft Edge", "Microsoft Edge Beta", "Microsoft Edge Dev", "Microsoft Edge Canary",
		"BraveSoftware/Brave-Browser", "BraveSoftware/Brave-Browser-Beta", "BraveSoftware/Brave-Browser-Dev",
		"BraveSoftware/Brave-Browser-Nightly",
		"Vivaldi", "Vivaldi Snapshot", "Arc",
		"com.operasoftware.Opera", "com.operasoftware.OperaNext", "com.operasoftware.OperaDeveloper",
		// Channels that no list names: covered by their form.
		"Google/Chrome Unstable", "Microsoft Edge Insider", "BraveSoftware/Brave-Browser-Alpha",
		"com.operasoftware.OperaAir",
	}
	for _, c := range channels {
		if err := os.MkdirAll(filepath.Join(support, c, "Default"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range channels {
		p := filepath.Join(support, c)
		if v := Check(p); v.Reason != ReasonSubtreeEqual {
			t.Errorf("%s as a whole: %+v", c, v)
		}
		if v := Check(filepath.Join(p, "Default", "Login Data")); v.Reason != ReasonSubtreeInside {
			t.Errorf("inside %s: %+v", c, v)
		}
	}
	// The caches of the same channels stay allowed, and a neighbour
	// that only shares the start of a word stays an ordinary folder.
	for _, p := range []string{
		"Library/Caches/Google/Chrome Beta", "Library/Caches/Microsoft Edge Dev",
		"Library/Caches/BraveSoftware/Brave-Browser-Nightly", "Library/Caches/com.operasoftware.OperaNext",
		"Library/Application Support/Google/Chromecast", "Library/Application Support/VivaldiTools",
	} {
		full := filepath.Join(home, p)
		if err := os.MkdirAll(full, 0o755); err != nil {
			t.Fatal(err)
		}
		if v := Check(full); !v.Allowed {
			t.Errorf("%s: %+v", p, v)
		}
	}
}

// A browser folder that cannot be listed may hold a channel: it is refused.
func TestChannelFolderThatCannotBeListedIsProtected(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a folder of mode 0")
	}
	home := fakeHome(t)
	dir := filepath.Join(home, "Library/Application Support/Google")
	if err := os.MkdirAll(filepath.Join(dir, "Chrome Unstable"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	got := channelFolders(home)
	if !slices.Contains(got, "~/Library/Application Support/Google") {
		t.Errorf("channel folders = %q", got)
	}
}
