package catalogue

import (
	"slices"
	"strings"
	"testing"
)

// Folders that hold the only copy of a person's work are review items that go
// to the Trash, and no safe entry claims them or anything inside them.
func TestCachesWithOnlyCopiesAreNotSafe(t *testing.T) {
	c := builtin(t)
	general, ok := c.Entry("cleanup.user-caches")
	if !ok {
		t.Fatal("no entry cleanup.user-caches")
	}
	for _, p := range []string{
		"Library/Caches/JetBrains/Idea2024.1",
		"Library/Caches/Google/AndroidStudio2024.1",
		"Library/Caches/pypoetry",
	} {
		e, ok := c.Claim(strings.Split(p, "/"))
		if !ok || e.Risk != RiskReview || e.Remove != RemoveTrash || e.CanDeletePermanently {
			t.Errorf("%s: claimed by %q (%s, %s, permanent %v)", p, e.ID, e.Risk, e.Remove, e.CanDeletePermanently)
		}
		// The rule for all caches must leave it alone, so that the folder
		// above it is never deleted whole.
		if !slices.ContainsFunc(general.Excludes, func(x Pattern) bool { return x.Match(strings.Split(p, "/")) }) {
			t.Errorf("%s: the rule for all caches does not leave it out", p)
		}
	}
}

func TestVirtualMachineOwnersAndPaths(t *testing.T) {
	c := builtin(t)
	want := map[string][]string{
		"vm.docker.orbstack": {"dev.kdrag0n.MacVirt"},
		"vm.linux.lima":      {"/usr/local/bin/limactl"},
		"vm.linux.colima":    {"/opt/homebrew/bin/limactl", "/usr/local/bin/limactl", "/usr/local/bin/colima"},
		"vm.linux.podman":    {"/opt/homebrew/bin/vfkit", "/usr/local/bin/gvproxy", "/opt/podman/bin/krunkit"},
		"vm.other.tart":      {"/usr/local/bin/tart"},
		"vm.android.avd":     {"/opt/homebrew/share/android-commandlinetools/emulator/qemu/darwin-aarch64/qemu-system-aarch64"},
	}
	for id, owners := range want {
		e, ok := c.Entry(id)
		if !ok {
			t.Fatalf("no entry %s", id)
		}
		for _, o := range owners {
			if !slices.Contains(e.Owners, o) {
				t.Errorf("%s: owner %s is missing from %v", id, o, e.Owners)
			}
		}
	}
	base := ".local/share/containers/podman/machine"
	for _, p := range []string{"/machine", "/machine.pub", "/port-alloc.dat", "/cache"} {
		if e, ok := c.Claim(strings.Split(base+p, "/")); ok {
			t.Errorf("%s is claimed by %s", p, e.ID)
		}
	}
	for _, p := range []string{"/applehv", "/libkrun", "/qemu"} {
		if e, ok := c.Claim(strings.Split(base+p, "/")); !ok || e.ID != "vm.linux.podman" || e.Kind != KindDir {
			t.Errorf("%s: claimed by %q", p, e.ID)
		}
	}
}

func TestSecurityAndPasswordAppsAreProtected(t *testing.T) {
	c := builtin(t)
	for _, id := range []string{
		"at.obdev.littlesnitch", "com.agilebits.onepassword-osx", "in.sinew.Enpass-Desktop",
		"com.markmcguill.strongbox.mac", "me.proton.pass.electron", "me.proton.pass.catalyst",
	} {
		if _, ok := c.ProtectedApp(id); !ok {
			t.Errorf("%s is not protected", id)
		}
	}
}

func TestRawFileIsNoImage(t *testing.T) {
	if k := builtin(t).FileKind("Docker.raw"); k == "image" || k == "images" {
		t.Error("a .raw file is listed as an image")
	}
}

func TestValuePatternWithTopLevelAlternative(t *testing.T) {
	for _, p := range []string{"^a|b$", "^[|]a|b$", "^(a)|b$", "^[a[]|b$", "^[]]|b$", "^[a^]|b$"} {
		if _, err := compileValuePattern(p); err == nil {
			t.Errorf("%q was accepted", p)
		}
	}
	for _, p := range []string{"^(a|b)$", "^[a|b]+$", "^[]|]+$", "^a\\|b$", "^(?:a|b(c|d))$"} {
		if _, err := compileValuePattern(p); err != nil {
			t.Errorf("%q: %v", p, err)
		}
	}
}
