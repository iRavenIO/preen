package paths

import (
	"fmt"
	"go/ast"
	"go/build"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// The tests in this file run without the preentest tag, so they see the
// package as a release build does.

// TestMain lets the test binary act as a child process that prints Home().
func TestMain(m *testing.M) {
	switch os.Getenv("PREEN_PATHS_TEST_CHILD") {
	case "1":
		fmt.Print(Home())
		os.Exit(0)
	case "system":
		root, err := SystemRoot()
		fmt.Print(root)
		if err != nil {
			fmt.Print(" error: " + err.Error())
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// TestHomeIgnoresEnvironment starts a child with the root-related variables
// set from its first instruction, so nothing can have cached the real value.
func TestHomeIgnoresEnvironment(t *testing.T) {
	u, err := user.Current()
	if err != nil {
		t.Skip("no user database entry:", err)
	}
	fake := t.TempDir()
	cmd := exec.Command(os.Args[0])
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"PREEN_PATHS_TEST_CHILD=1",
		"HOME=" + fake, "PREEN_ROOT=" + fake, "PREEN_HOME=" + fake, "PREENTEST_ROOT=" + fake,
	}
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(out), filepath.Clean(u.HomeDir); got != want {
		t.Fatalf("child Home() = %q, want %q: the environment changed the home", got, want)
	}
}

// TestOsusergoBuildIsRefused: with the osusergo tag the standard library
// reads $HOME, so the package must not build.
func TestOsusergoBuildIsRefused(t *testing.T) {
	goBin := filepath.Join(runtime.GOROOT(), "bin", "go")
	if _, err := os.Stat(goBin); err != nil {
		t.Skip("no go tool:", err)
	}
	out, err := exec.Command(goBin, "build", "-tags", "osusergo", ".").CombinedOutput()
	if err == nil {
		t.Fatal("go build -tags osusergo succeeded")
	}
	if !strings.Contains(string(out), "osusergo") {
		t.Fatalf("build failed for another reason:\n%s", out)
	}
}

// importNames maps the local name of each import to its path. A dot import
// is recorded under ".".
func importNames(f *ast.File) map[string]string {
	m := map[string]string{}
	for _, imp := range f.Imports {
		p, _ := strconv.Unquote(imp.Path.Value)
		name := p[strings.LastIndex(p, "/")+1:]
		if imp.Name != nil {
			name = imp.Name.Name
		}
		m[name] = p
	}
	return m
}

var bannedCalls = map[string]bool{
	"os.Getenv": true, "os.LookupEnv": true, "os.Environ": true, "os.ExpandEnv": true,
	"os.Expand": true, "os.UserHomeDir": true, "os.Args": true, "syscall.Getenv": true, "syscall.Environ": true,
	"golang.org/x/sys/unix.Getenv": true, "golang.org/x/sys/unix.Environ": true,
}

// homeVars are the variables that hold the root.
var homeVars = map[string]bool{"homePlain": true, "homeResolved": true}

// testOnlyNames are the variables of the preentest file that hold the fake
// home and the fake system root. No file of a release build may mention one.
var testOnlyNames = map[string]bool{
	"rootMu": true, "overridden": true, "overridePlain": true, "overrideRes": true,
	"sysOverridden": true, "sysOverridePlain": true, "sysOverrideRes": true,
}

// isConstantSysRoot reports whether fd is exactly
//
//	func sysRoot() (plain, resolved string) { return "/", "/" }
//
// with no variable behind either value.
func isConstantSysRoot(fd *ast.FuncDecl) bool {
	if fd.Body == nil || len(fd.Body.List) != 1 {
		return false
	}
	ret, ok := fd.Body.List[0].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 2 {
		return false
	}
	for _, r := range ret.Results {
		lit, ok := r.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING || lit.Value != `"/"` {
			return false
		}
	}
	return true
}

func isHomeVar(e ast.Expr) bool {
	id, ok := e.(*ast.Ident)
	return ok && homeVars[id.Name]
}

// violations lists what a release file must not do. Imports are resolved
// by path, so an alias does not hide a use. name is the file name.
func violations(name string, f *ast.File) []string {
	var out []string
	add := func(s string) { out = append(out, s) }
	names := importNames(f)
	for local, p := range names {
		if p == "flag" {
			add("imports flag")
		}
		if local == "." && (p == "os" || p == "syscall" || p == "golang.org/x/sys/unix") {
			add("dot-imports " + p)
		}
	}
	homeFile := name == "home.go"
	allowedIdents := homeFile || name == "root_release.go"

	// Package-level variables initialised by a call of a function literal
	// run code at start-up; only home.go may.
	for _, d := range f.Decls {
		gd, ok := d.(*ast.GenDecl)
		if !ok || homeFile {
			continue
		}
		for _, sp := range gd.Specs {
			vs, ok := sp.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for _, v := range vs.Values {
				if call, ok := v.(*ast.CallExpr); ok {
					fun := call.Fun
					for {
						p, ok := fun.(*ast.ParenExpr)
						if !ok {
							break
						}
						fun = p.X
					}
					if _, ok := fun.(*ast.FuncLit); ok {
						add("package variable initialised by a function literal call")
					}
				}
			}
		}
	}

	for _, d := range f.Decls {
		fn := ""
		if fd, ok := d.(*ast.FuncDecl); ok {
			fn = fd.Name.Name
			if fd.Recv == nil && fn == "init" && !homeFile {
				add("declares init")
			}
			if fd.Recv == nil && strings.HasSuffix(fn, "ForTest") {
				add("declares " + fn)
			}
			if fd.Recv == nil && fn == "sysRoot" {
				if name != "root_release.go" {
					add("declares sysRoot outside root_release.go")
				} else if !isConstantSysRoot(fd) {
					add("sysRoot is not the constant \"/\"")
				}
			}
		}
		ast.Inspect(d, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.Ident:
				if homeVars[x.Name] && !allowedIdents {
					add("mentions " + x.Name)
				}
				if testOnlyNames[x.Name] {
					add("mentions the test-only " + x.Name)
				}
			case *ast.SelectorExpr:
				if id, ok := x.X.(*ast.Ident); ok {
					p := names[id.Name]
					if bannedCalls[p+"."+x.Sel.Name] {
						add("uses " + p + "." + x.Sel.Name)
					}
					if p == "flag" {
						add("uses flag")
					}
				}
			case *ast.ValueSpec:
				for _, id := range x.Names {
					if strings.HasSuffix(id.Name, "ForTest") {
						add("declares " + id.Name)
					}
					if homeVars[id.Name] && len(x.Values) > 0 {
						add("initialises " + id.Name)
					}
					if id.Name == "sysRoot" {
						add("declares a variable named sysRoot")
					}
				}
			case *ast.UnaryExpr:
				if x.Op == token.AND && isHomeVar(x.X) {
					add("takes the address of a home variable")
				}
			case *ast.Field:
				for _, id := range x.Names {
					if id.Name == "sysRoot" {
						add("declares a parameter or field named sysRoot")
					}
				}
			case *ast.AssignStmt:
				if x.Tok == token.DEFINE {
					for _, l := range x.Lhs {
						if id, ok := l.(*ast.Ident); ok && id.Name == "sysRoot" {
							add("declares a variable named sysRoot")
						}
					}
				}
				if fn == "loadHome" {
					return true
				}
				for _, l := range x.Lhs {
					if isHomeVar(l) {
						add("assigns a home variable outside loadHome")
					}
				}
			case *ast.IncDecStmt:
				if fn != "loadHome" && isHomeVar(x.X) {
					add("changes a home variable outside loadHome")
				}
			case *ast.RangeStmt:
				if fn != "loadHome" && (isHomeVar(x.Key) || isHomeVar(x.Value)) {
					add("ranges into a home variable outside loadHome")
				}
			}
			return true
		})
	}
	return out
}

func TestViolationsDetectsEachRule(t *testing.T) {
	cases := map[string]string{
		"setter":                    `package p; func SetRootForTest(d string) {}`,
		"setter renamed":            `package p; func MoveRootForTest(d string) {}`,
		"setter var":                `package p; var SetRootForTest = func(d string) {}`,
		"getenv":                    `package p; import "os"; var _ = os.Getenv("X")`,
		"lookup":                    `package p; import "os"; var _, _ = os.LookupEnv("X")`,
		"environ":                   `package p; import "os"; var _ = os.Environ()`,
		"aliased os":                `package p; import o "os"; var _ = o.Getenv("PREEN_ROOT")`,
		"syscall":                   `package p; import sc "syscall"; var _, _ = sc.Getenv("X")`,
		"unix":                      `package p; import u "golang.org/x/sys/unix"; var _, _ = u.Getenv("X")`,
		"dot import":                `package p; import . "os"; var _ = 1`,
		"flag":                      `package p; import f "flag"; var _ = f.Parse`,
		"home assigned":             `package p; var homePlain string; func other() { homePlain = "x" }`,
		"bypass a: setter var":      `package p; var useRoot = func(d string) { loadHome(); homePlain, homeResolved = d, d }`,
		"bypass b: address + init":  `package p; import "os"; var hp, hr = &homePlain, &homeResolved; func init() { *hp = os.Args[1]; *hr = os.Args[1] }`,
		"bypass c: var initialiser": `package p; var _ = func() bool { homePlain = "x"; return true }()`,
		"bypass d: UserHomeDir":     `package p; import o "os"; func f() { _, _ = o.UserHomeDir() }`,
		"os.Args":                   `package p; import o "os"; var _ = o.Args`,
		"define":                    `package p; func f() { homePlain := "x"; _ = homePlain }`,
		"incdec":                    `package p; func f() { homeResolved++ }`,
		"range":                     `package p; func f() { for homePlain = range []string{} {} }`,
		"init only":                 `package p; func init() {}`,
		"func lit call":             `package p; var v = (func() int { return 1 })()`,
		"flag use":                  `package p; import "flag"; var _ = flag.Args`,
		"system setter":             `package p; func SetSystemRootForTest(d string) {}`,
		"system var":                `package p; var sysOverridePlain string`,
		"system var read":           `package p; func f() string { return sysOverridePlain }`,
		"system lock":               `package p; func f() { rootMu.Lock() }`,
		"sysRoot variable":          `package p; var sysRoot = func() (string, string) { return "/", "/" }`,
		"sysRoot short declaration": `package p; func f() { sysRoot := func() (string, string) { return "/tmp", "/tmp" }; _ = sysRoot }`,
		"sysRoot parameter":         `package p; func f(sysRoot func() string) {}`,
		"sysRoot result":            `package p; func f() (sysRoot string) { return }`,
		"sysRoot struct field":      `package p; type t struct{ sysRoot string }`,
		"sysRoot elsewhere":         `package p; func sysRoot() (string, string) { return "/", "/" }`,
	}
	for name, src := range cases {
		f, err := parser.ParseFile(token.NewFileSet(), "x.go", src, 0)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(violations("x.go", f)) == 0 {
			t.Errorf("%s: violation not detected", name)
		}
	}
	for _, src := range []string{
		`package p; func F() {}`,
		`package p; var homePlain string; func loadHome() { homePlain = "x" }`,
	} {
		f, _ := parser.ParseFile(token.NewFileSet(), "home.go", src, 0)
		if v := violations("home.go", f); len(v) != 0 {
			t.Errorf("clean source reported: %v", v)
		}
	}
	// The one allowed spelling of sysRoot, in its own file.
	f, _ := parser.ParseFile(token.NewFileSet(), "root_release.go",
		`package p; func sysRoot() (plain, resolved string) { return "/", "/" }`, 0)
	if v := violations("root_release.go", f); len(v) != 0 {
		t.Errorf("the constant sysRoot reported: %v", v)
	}
}

// TestSysRootMustBeTheConstant: in its own file, sysRoot is accepted only
// as the one constant return.
func TestSysRootMustBeTheConstant(t *testing.T) {
	for name, body := range map[string]string{
		"variable":    `var where = "/"; func sysRoot() (string, string) { return where, where }`,
		"statement":   `func sysRoot() (string, string) { _ = 1; return "/", "/" }`,
		"other value": `func sysRoot() (string, string) { return "/tmp", "/tmp" }`,
		"one value":   `func sysRoot() (string, string) { return "/", "/tmp" }`,
		"call":        `func sysRoot() (string, string) { return f(), "/" }; func f() string { return "/" }`,
		"empty":       `func sysRoot() (string, string) { return }`,
		"no body":     `func sysRoot() (string, string)`,
	} {
		f, err := parser.ParseFile(token.NewFileSet(), "root_release.go", "package p; "+body, 0)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(violations("root_release.go", f)) == 0 {
			t.Errorf("%s: not detected", name)
		}
	}
}

// exported lists the exported top-level names of a file, methods as T.M.
func exported(f *ast.File) []string {
	var out []string
	for _, d := range f.Decls {
		switch x := d.(type) {
		case *ast.FuncDecl:
			if !x.Name.IsExported() {
				continue
			}
			if x.Recv != nil && len(x.Recv.List) == 1 {
				t := x.Recv.List[0].Type
				if st, ok := t.(*ast.StarExpr); ok {
					t = st.X
				}
				if id, ok := t.(*ast.Ident); ok {
					out = append(out, id.Name+"."+x.Name.Name)
					continue
				}
			}
			out = append(out, x.Name.Name)
		case *ast.GenDecl:
			for _, s := range x.Specs {
				switch sp := s.(type) {
				case *ast.TypeSpec:
					if sp.Name.IsExported() {
						out = append(out, sp.Name.Name)
					}
				case *ast.ValueSpec:
					for _, id := range sp.Names {
						if id.IsExported() {
							out = append(out, id.Name)
						}
					}
				}
			}
		}
	}
	return out
}

// allowedExports is the whole exported API of a release build. A new
// exported name fails the test until someone adds it here on purpose.
var allowedExports = []string{
	// The allowance of browser data and its table.
	"BrowserAt", "BrowserCookies", "BrowserFile", "BrowserHistory", "BrowserKind", "BrowserPlace", "BrowserPlaces", "CheckBrowserData",
	"ProfileChromium", "ProfileFirefox", "ProfileNone", "ProfileShape", "ProfileShape.IsProfile", "ProfileUUID",
	"ReasonBrowserShape", "SidecarSuffixes",
	// The allowance of the lists of recent items.
	"CheckRecentList", "ReasonRecentShape", "RecentAppFolder", "RecentApps", "RecentAt", "RecentDocuments", "RecentFolder",
	"RecentKind", "RecentOfApps", "RecentServers",
	"CheckPlugin", "PluginAt", "PluginFolder", "PluginFolder.Holds", "PluginFolders", "PluginKind", "ReasonPluginShape",
	"LanguageCode", "CheckMailAttachment", "CheckPhotosCache", "CheckLanguageFolder", "ReasonMailShape", "ReasonPhotosShape", "ReasonLanguageShape", "ReasonNotYours",
	"Check", "CheckBundle", "CheckLaunchAgent", "CheckPreference", "CheckResolved", "Checker", "Checker.Check", "Checker.CheckRecentList", "Checker.CheckResolved",
	"Contains", "Equal", "Expand", "Home", "Inside", "NewChecker", "None",
	"Protected", "ProtectedName", "Reason", "ReasonBundleLink", "ReasonBundleShape",
	"ReasonBundleSystem", "ReasonGone", "ReasonNone", "ReasonNotAbsolute",
	"ReasonNotDirectory", "ReasonNotRegular", "ReasonOtherDevice", "ReasonOutsideAppRoots",
	"ReasonPreferenceLink", "ReasonPreferenceShape", "ReasonLaunchAgentLink", "ReasonLaunchAgentShape",
	"ReasonOutsideHome", "ReasonRootContains", "ReasonRootEqual",
	"ReasonSubtreeContains", "ReasonSubtreeEqual", "ReasonSubtreeInside",
	"ReasonUnresolvable", "Relate", "Relation", "SystemPath", "SystemRoot", "Verdict",
	// The root allow-list, the root protected list and their checker.
	"NewRootChecker", "RootChecker", "RootChecker.CheckAct", "RootChecker.CheckPlugin", "RootChecker.CheckRead",
	"RootPlace", "RootPlaces", "RootProtect", "RootProtectedList", "RootReason", "RootReasonExcluded", "RootReasonLink",
	"RootReasonHardLink", "RootReasonOtherDevice", "RootReasonNone", "RootReasonNotAbsolute", "RootReasonNotAllowed", "RootReasonNotClean", "RootReasonNotFile",
	"RootReasonPlaceItself", "RootReasonProtected", "RootReasonReadOnly", "RootReasonRestricted", "RootReasonShape",
	"RootReasonTooDeep", "RootReasonUnresolved", "RootReasonWritable", "RootShape", "RootShapeAny", "RootShapeApp", "RootShapeID",
	"RootShapePlist", "RootVerdict",
}

// buildExpr returns the //go:build expression of a file, or nil.
func buildExpr(t *testing.T, name string) constraint.Expr {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "package ") {
			break
		}
		if constraint.IsGoBuild(line) {
			e, err := constraint.Parse(line)
			if err != nil {
				t.Fatal(err)
			}
			return e
		}
	}
	return nil
}

// TestReleaseBuildCannotChangeRoot checks the files of a release build: no
// way to read the environment or set the root, a fixed exported API, and
// only one file that depends on the preentest tag.
func TestReleaseBuildCannotChangeRoot(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	ctx := build.Default
	ctx.BuildTags = nil // no preentest
	var api []string
	released, tagged := 0, 0
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		expr := buildExpr(t, name)
		positive := expr != nil &&
			expr.Eval(func(tag string) bool { return tag == "preentest" }) &&
			!expr.Eval(func(string) bool { return false })
		if positive {
			tagged++
			if name != "root_test_tag.go" {
				t.Errorf("%s depends on preentest; only root_test_tag.go may", name)
			}
			if expr.String() != "preentest" {
				t.Errorf("%s constraint is %q, want exactly preentest", name, expr)
			}
			continue
		}
		if name == "root_test_tag.go" {
			t.Errorf("root_test_tag.go has constraint %v, want preentest", expr)
		}
		ok, err := ctx.MatchFile(".", name)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			// The only other excluded file is the osusergo refusal.
			if expr == nil || expr.String() != "osusergo" {
				t.Errorf("%s does not compile in a release build", name)
			}
			continue
		}
		released++
		if v := violations(name, f); len(v) > 0 {
			t.Errorf("%s is part of the release build and %s", name, strings.Join(v, ", "))
		}
		api = append(api, exported(f)...)
	}
	if released == 0 || tagged != 1 {
		t.Fatalf("guard saw %d release files and %d preentest files", released, tagged)
	}
	sort.Strings(api)
	want := append([]string(nil), allowedExports...)
	sort.Strings(want)
	if strings.Join(api, " ") != strings.Join(want, " ") {
		t.Errorf("exported API changed:\n got  %v\n want %v", api, want)
	}
	// The constant must be where the guard looks for it, so it is not vacuous.
	rf, err := parser.ParseFile(token.NewFileSet(), "root_release.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, d := range rf.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok && fd.Recv == nil && fd.Name.Name == "sysRoot" {
			found = isConstantSysRoot(fd)
		}
	}
	if !found {
		t.Error("root_release.go has no constant sysRoot")
	}
	// The setters must be in the tagged file, so the guard is not vacuous.
	tf, _ := parser.ParseFile(token.NewFileSet(), "root_test_tag.go", nil, 0)
	for _, want := range []string{"SetRootForTest", "SetSystemRootForTest", "sysRoot"} {
		has := false
		for _, d := range tf.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok && fd.Recv == nil && fd.Name.Name == want {
				has = true
			}
		}
		if !has {
			t.Errorf("root_test_tag.go does not declare %s", want)
		}
	}
}
