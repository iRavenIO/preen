//go:build preentest

package root

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/firewall"
)

func TestVetPfctlArgsAcceptsItsLists(t *testing.T) {
	for _, args := range [][]string{
		{"-a", "com.apple/250.Preen", "-t", "preen_block_out", "-T", "replace", "-f", pfDir + "/preen_block_out.table"},
		{"-a", "com.apple/250.Preen", "-t", "preen_block_in", "-T", "replace", "-f", pfDir + "/preen_block_in.table"},
		{"-a", "com.apple/250.Preen", "-f", pfDir + "/anchor.conf"},
		{"-E"},
		{"-a", "com.apple/250.Preen", "-F", "all"},
		{"-s", "info"},
		{"-s", "rules"},
		{"-a", "com.apple/250.Preen", "-s", "rules"},
		{"-X", "1"},
		{"-X", "12345678901234567890"},
	} {
		if err := vetPfctlArgs(args); err != nil {
			t.Errorf("%q refused: %v", args, err)
		}
	}
}

func TestVetPfctlArgsRefusals(t *testing.T) {
	tbl := func(table, path string) []string {
		return []string{"-a", "com.apple/250.Preen", "-t", table, "-T", "replace", "-f", path}
	}
	for name, args := range map[string][]string{
		"other anchor":         {"-a", "com.apple/250.Other", "-f", pfDir + "/anchor.conf"},
		"main ruleset":         {"-a", "", "-f", pfDir + "/anchor.conf"},
		"anchor wildcard":      {"-a", "com.apple/*", "-F", "all"},
		"other table":          tbl("preen_allow", pfDir+"/preen_block_out.table"),
		"table file of other":  tbl("preen_block_in", pfDir+"/preen_block_out.table"),
		"table add":            {"-a", "com.apple/250.Preen", "-t", "preen_block_out", "-T", "add", "-f", pfDir + "/preen_block_out.table"},
		"relative path":        {"-a", "com.apple/250.Preen", "-f", "firewall/anchor.conf"},
		"other folder":         {"-a", "com.apple/250.Preen", "-f", "/tmp/anchor.conf"},
		"dot dot":              {"-a", "com.apple/250.Preen", "-f", pfDir + "/../../../../etc/anchor.conf"},
		"unclean":              {"-a", "com.apple/250.Preen", "-f", pfDir + "//anchor.conf"},
		"other base name":      {"-a", "com.apple/250.Preen", "-f", pfDir + "/rules.conf"},
		"table as anchor file": {"-a", "com.apple/250.Preen", "-f", pfDir + "/preen_block_out.table"},
		"stdin":                {"-a", "com.apple/250.Preen", "-f", "-"},
		"extra argument":       {"-a", "com.apple/250.Preen", "-F", "all", "-q"},
		"extra on enable":      {"-E", "-d"},
		"pf.conf":              {"-f", "/etc/pf.conf"},
		"disable":              {"-d"},
		"flush all":            {"-F", "all"},
		"flush rules only":     {"-a", "com.apple/250.Preen", "-F", "rules"},
		"token letter":         {"-X", "12a"},
		"token 21 digits":      {"-X", "123456789012345678901"},
		"token empty":          {"-X", ""},
		"token sign":           {"-X", "-1"},
		"empty list":           {},
		"nil list":             nil,
		"show":                 {"-s", "all"},
		"show info and more":   {"-s", "info", "-a"},
		"show other anchor":    {"-a", "com.apple/250.Other", "-s", "rules"},
		"show all of anchor":   {"-a", "com.apple/250.Preen", "-s", "all"},
	} {
		if err := vetPfctlArgs(args); err == nil {
			t.Errorf("%s: %q accepted", name, args)
		}
	}
}

func TestPfctlRunRefusedArgsNeverStart(t *testing.T) {
	started := 0
	defer SetPfctlForTest(func(context.Context, []string) (string, string, int, error) {
		started++
		return "", "", 0, nil
	})()
	for _, args := range [][]string{{"-d"}, {"-f", "/etc/pf.conf"}, {"-X", "1a"}, {}} {
		if _, _, _, err := (Pfctl{}).Run(context.Background(), args); err == nil {
			t.Errorf("%q: no error", args)
		}
	}
	if started != 0 {
		t.Fatalf("pfctl started %d times", started)
	}
	if _, _, _, err := (Pfctl{}).Run(context.Background(), []string{"-E"}); err != nil || started != 1 {
		t.Fatalf("a good list: %v, started %d", err, started)
	}
}

func TestPfctlDefaultRefusesInTestBuild(t *testing.T) {
	defer SetPfctlForTest(nil)()
	_, _, _, err := (Pfctl{}).Run(context.Background(), []string{"-E"})
	if err == nil || !strings.Contains(err.Error(), "pfctl is not run in a test build") {
		t.Fatalf("err %v", err)
	}
}

// The names of package firewall are the ones the runner accepts, and every
// list firewall.PF builds passes the check.
func TestPfctlNamesMatchFirewall(t *testing.T) {
	if firewall.Anchor != pfAnchor || firewall.TableOut != pfTableOut || firewall.TableIn != pfTableIn {
		t.Fatal("the names of package firewall and of the runner differ")
	}
	var seen [][]string
	defer SetPfctlForTest(func(_ context.Context, args []string) (string, string, int, error) {
		seen = append(seen, args)
		if args[0] == "-E" {
			return "", "Token : 99\n", 0, nil
		}
		if len(args) == 2 && args[1] == "rules" {
			return "anchor \"com.apple/*\" all\n", "", 0, nil
		}
		return "", "", 0, nil
	})()
	p := firewall.PF{Runner: Pfctl{}, Dir: filepath.Join(t.TempDir(), "firewall")}
	old := pfDir
	pfDir = p.Dir
	defer func() { pfDir = old }()
	out := firewall.Output{
		Anchor: "table <preen_block_out> persist\nblock drop out quick on ! lo0 from any to <preen_block_out>\n",
		Tables: map[string][]string{firewall.TableOut: {"192.0.2.1"}},
	}
	if err := p.Apply(context.Background(), out); err != nil {
		t.Fatal(err)
	}
	if err := p.Clear(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 8 {
		t.Fatalf("pfctl got %d lists, want 8: %q", len(seen), seen)
	}
}

// With a text on standard input only the loads of the one anchor are taken,
// and only a text of the kind the file would hold.
func TestVetPfctlInput(t *testing.T) {
	anchor := []string{"-a", "com.apple/250.Preen", "-f", "-"}
	table := []string{"-a", "com.apple/250.Preen", "-t", "preen_block_out", "-T", "replace", "-f", "-"}
	if err := vetPfctlInput(anchor, []byte("block drop out from any to 203.0.113.7\n")); err != nil {
		t.Errorf("anchor: %v", err)
	}
	if err := vetPfctlInput(table, []byte("203.0.113.7\n!10.0.0.0/8\n2001:db8::1\n")); err != nil {
		t.Errorf("table: %v", err)
	}
	for name, c := range map[string]struct {
		args []string
		in   string
	}{
		"a pass rule":     {anchor, "block drop all\n  pass out all\n"},
		"a nested pass":   {anchor, "anchor \"x\" { pass all }\n"},
		"another rule":    {anchor, "scrub in all\n"},
		"a strange byte":  {anchor, "block\tall\n"},
		"a name in table": {table, "example.com\n"},
		"a zone":          {table, "fe80::1%en0\n"},
		"another anchor":  {[]string{"-a", "com.apple/1", "-f", "-"}, ""},
		"another table":   {[]string{"-a", "com.apple/250.Preen", "-t", "x", "-T", "replace", "-f", "-"}, ""},
		"main rule set":   {[]string{"-f", "-"}, ""},
		"enable":          {[]string{"-E"}, ""},
	} {
		if vetPfctlInput(c.args, []byte(c.in)) == nil {
			t.Errorf("%s is taken", name)
		}
	}
	if _, _, _, err := (Pfctl{}).Run(context.Background(), anchor); err == nil {
		t.Error("Run takes standard input")
	}
}
