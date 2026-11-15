package relguard

import "testing"

func TestEachBannedThingIsSeen(t *testing.T) {
	rules := Rules{AllowedImports: map[string]bool{"os": true, UnixPkg: true, "syscall": true, "io": true}}
	for name, src := range map[string]string{
		"os.Remove":      `package p; import "os"; func f() { os.Remove("x") }`,
		"os.Getenv":      `package p; import "os"; func f() { os.Getenv("x") }`,
		"os.LookupEnv":   `package p; import "os"; func f() { os.LookupEnv("x") }`,
		"os.OpenFile":    `package p; import "os"; func f() { os.OpenFile("x", 0, 0) }`,
		"unix.Syscall":   `package p; import "golang.org/x/sys/unix"; func f() { unix.Syscall(0, 0, 0, 0) }`,
		"unix.RawSys":    `package p; import "golang.org/x/sys/unix"; func f() { unix.RawSyscall(0, 0, 0, 0) }`,
		"unix.Clonefile": `package p; import "golang.org/x/sys/unix"; func f() { unix.Clonefile("a", "b", 0) }`,
		"unix.Copyfile":  `package p; import "golang.org/x/sys/unix"; func f() { unix.Copyfile }`,
		"unix.Mount":     `package p; import "golang.org/x/sys/unix"; func f() { unix.Mount }`,
		"unix.Unmount":   `package p; import "golang.org/x/sys/unix"; func f() { unix.Unmount }`,
		"Setattrlist":    `package p; import "golang.org/x/sys/unix"; func f() { unix.Setattrlist }`,
		"Futimes":        `package p; import "golang.org/x/sys/unix"; func f() { unix.Futimes(0, nil) }`,
		"Utimes":         `package p; import "golang.org/x/sys/unix"; func f() { unix.UtimesNano("a", nil) }`,
		"Write method":   `package p; type f struct{}; func (f) Write() {}; func g(x f) { x.Write() }`,
		"WriteString":    `package p; func g(x interface{ WriteString(string) }) { x.WriteString("") }`,
		"Open write":     `package p; import "golang.org/x/sys/unix"; func f() { unix.Open("a", unix.O_RDWR, 0) }`,
		"Open number":    `package p; import "golang.org/x/sys/unix"; func f() { unix.Open("a", 0, 0) }`,
		"Openat flags":   `package p; import "golang.org/x/sys/unix"; func f() { unix.Openat(1, "a", unix.O_RDONLY|unix.O_CREAT, 0) }`,
		"Open as value":  `package p; import "golang.org/x/sys/unix"; var o = unix.Open`,
		"syscall":        `package p; import "syscall"; func f() { syscall.Getpid() }`,
		"unsafe":         `package p; import "unsafe"; var _ unsafe.Pointer`,
		"os/exec":        `package p; import "os/exec"; var _ = exec.Command`,
		"not on list":    `package p; import "net"; var _ = net.IPv4len`,
		"cgo":            "package p\nimport \"C\"\n",
		"setter":         `package p; func SetXForTest() {}`,
		"dot import":     `package p; import . "os"`,
	} {
		if len(Problems("x.go", []byte(src), rules)) == 0 {
			t.Errorf("%s is not seen", name)
		}
	}
	ok := `package p
import "golang.org/x/sys/unix"
import "syscall"
const flags = unix.O_RDONLY | unix.O_DIRECTORY
func f(st interface{}) { unix.Openat(1, "a", flags|unix.O_NOFOLLOW, 0); _, _ = st.(*syscall.Stat_t) }
`
	if p := Problems("x.go", []byte(ok), Rules{AllowedImports: rules.AllowedImports, AllowSelectors: map[string]bool{"syscall.Stat_t": true}}); len(p) != 0 {
		t.Errorf("clean source reported: %v", p)
	}
	if p := Problems("x.go", []byte("//go:build preentest\n\npackage p\nimport \"os\"\nfunc SetXForTest() { os.Remove(\"x\") }\n"), rules); len(p) != 0 {
		t.Errorf("a test-only file is reported: %v", p)
	}
	only := Rules{AllowedImports: map[string]bool{"os": true, UnixPkg: true}, OnlyImport: map[string]string{"os": "a.go"}, OnlyIn: map[string]string{UnixPkg + ".Fstat": "a.go"}}
	if len(Problems("b.go", []byte(`package p; import "os"; var _ = os.Stdin`), only)) == 0 {
		t.Error("an import outside its file is not seen")
	}
	if len(Problems("b.go", []byte(`package p; import "golang.org/x/sys/unix"; func f() { unix.Fstat(0, nil) }`), only)) == 0 {
		t.Error("a call outside its file is not seen")
	}
}
