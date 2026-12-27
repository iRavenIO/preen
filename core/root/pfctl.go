package root

import (
	"context"
	"errors"
	"net/netip"
	"path/filepath"
	"strings"
	"time"
)

// The runner of pfctl for the firewall. It accepts the argument lists of
// vetPfctlArgs and nothing else. The anchor and table names
// and the file names are written here again, not imported: package root does
// not import package firewall. A test compares the two.

// pfctlBinary is the one path of the program.
const pfctlBinary = "/sbin/pfctl"

// pfctlTimeout is how long one pfctl command may run.
const pfctlTimeout = 10 * time.Second

// The names pfctl may be given.
const (
	pfAnchor      = "com.apple/250.Preen"
	pfTableOut    = "preen_block_out"
	pfTableIn     = "preen_block_in"
	pfAnchorFile  = "anchor.conf"
	pfFolder      = "/Library/Application Support/Preen/firewall"
	pfTableSuffix = ".table"
)

var errPfctlArgs = errors.New("root: not one of the argument lists of pfctl")

// vetPfctlArgs accepts exactly these lists:
//
//	-a com.apple/250.Preen -t preen_block_out -T replace -f <dir>/preen_block_out.table (and _in)
//	-a com.apple/250.Preen -f <dir>/anchor.conf
//	-E
//	-s info (read only)
//	-s rules (read only)
//	-a com.apple/250.Preen -s rules (read only)
//	-a com.apple/250.Preen -F all
//	-X <token>, the token 1 to 20 decimal digits
//
// A file path must be clean and lie in the helper's firewall folder.
func vetPfctlArgs(args []string) error {
	switch len(args) {
	case 1:
		if args[0] == "-E" {
			return nil
		}
	case 2:
		if args[0] == "-s" && (args[1] == "info" || args[1] == "rules") {
			return nil
		}
		if args[0] == "-X" && pfToken(args[1]) {
			return nil
		}
	case 4:
		if args[0] != "-a" || args[1] != pfAnchor {
			break
		}
		if args[2] == "-F" && args[3] == "all" {
			return nil
		}
		if args[2] == "-s" && args[3] == "rules" {
			return nil
		}
		if args[2] == "-f" && pfFile(args[3], pfAnchorFile) {
			return nil
		}
	case 8:
		if args[0] != "-a" || args[1] != pfAnchor || args[2] != "-t" || args[4] != "-T" || args[5] != "replace" || args[6] != "-f" {
			break
		}
		if (args[3] == pfTableOut || args[3] == pfTableIn) && pfFile(args[7], args[3]+pfTableSuffix) {
			return nil
		}
	}
	return errPfctlArgs
}

// pfToken says whether s is 1 to 20 decimal digits.
func pfToken(s string) bool {
	if len(s) < 1 || len(s) > 20 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// pfDir is the one folder a rule file may lie in. Only a test changes it.
var pfDir = pfFolder

// pfFile says whether path is clean and is the file base in the folder pfDir.
func pfFile(path, base string) bool {
	return filepath.IsAbs(path) && filepath.Clean(path) == path && path == filepath.Join(pfDir, base)
}

// Pfctl runs pfctl for the firewall. It is the Runner of package firewall's
// PF in the helper.
type Pfctl struct{}

// Run vets the argument list and then starts pfctl. A list the check refuses
// never starts. Exit 0 is success; an error means pfctl did not run to its end.
func (Pfctl) Run(ctx context.Context, args []string) (stdout, stderr string, exit int, err error) {
	if err := vetPfctlArgs(args); err != nil {
		return "", "", -1, err
	}
	return startWithInput(ctx, append([]string(nil), args...), nil)
}

// RunInput is Run for a load whose text goes to the standard input of pfctl:
// for a disk that cannot be written.
func (Pfctl) RunInput(ctx context.Context, args []string, input []byte) (stdout, stderr string, exit int, err error) {
	if input == nil {
		return "", "", -1, errPfctlArgs
	}
	return startWithInput(ctx, append([]string(nil), args...), input)
}

// pfctlInputMax is the most bytes of a text given to pfctl.
const pfctlInputMax = 16 << 20

// anchorLineAllowed says whether a line of an anchor list is empty, a comment, a
// table or a block rule.
func anchorLineAllowed(l string) bool {
	l = strings.TrimLeft(l, " ")
	return l == "" || strings.HasPrefix(l, "#") || strings.HasPrefix(l, "table <") || strings.HasPrefix(l, "block drop ")
}

// vetPfctlInput accepts the table and anchor lists with "-" in the place of
// the file, and a text of the kind the file would hold: no pass rule, and in a
// table only addresses and ranges.
func vetPfctlInput(args []string, input []byte) error {
	n := len(args)
	if (n != 4 && n != 8) || args[n-1] != "-" || args[n-2] != "-f" || len(input) > pfctlInputMax {
		return errPfctlArgs
	}
	name := pfAnchorFile
	if n == 8 {
		name = args[3] + pfTableSuffix
	}
	asFile := append(append([]string(nil), args[:n-1]...), filepath.Join(pfDir, name))
	if err := vetPfctlArgs(asFile); err != nil {
		return err
	}
	for _, c := range input {
		if c != '\n' && (c < 0x20 || c > 0x7e) {
			return errPfctlArgs
		}
	}
	for _, l := range strings.Split(strings.TrimSuffix(string(input), "\n"), "\n") {
		// Only the kinds of line the firewall writes: a pass rule can also stand
		// inside another statement.
		if n == 4 && !anchorLineAllowed(l) {
			return errPfctlArgs
		}
		if n == 8 && len(input) > 0 {
			e := strings.TrimPrefix(l, "!")
			if _, err := netip.ParsePrefix(e); err != nil {
				if a, err := netip.ParseAddr(e); err != nil || a.Zone() != "" {
					return errPfctlArgs
				}
			}
		}
	}
	return nil
}

// startWithInput starts pfctl. Its callers checked the argument list, and
// pfctlStart checks it again.
func startWithInput(ctx context.Context, args []string, input []byte) (string, string, int, error) {
	return pfctlStart(ctx, args, input)
}
