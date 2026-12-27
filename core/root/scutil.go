package root

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// The runner of scutil for the keeper of the kept addresses. It runs one program with one fixed argument
// list and takes nothing from a caller: the report of "scutil --dns" lists the
// name servers of every resolver of the Mac, a VPN's too, so a block made from
// a DNS answer never takes one of them. It only reads.

// scutilBinary is the one path of the program.
const scutilBinary = "/usr/sbin/scutil"

const (
	// scutilTimeout is how long the report may take.
	scutilTimeout = 2 * time.Second
	// scutilMaxOutput is the most output that is accepted: 256 KiB. More is a
	// failed read, not a short list.
	scutilMaxOutput = 256 << 10
)

// scutilArgs is the one argument list.
var scutilArgs = []string{"--dns"}

// scutilStarter starts scutil with the fixed list and gives its output and
// whether the output was cut at the limit of the reader.
type scutilStarter func(ctx context.Context, args []string) (out []byte, cut bool, err error)

// ScutilDNS runs "/usr/sbin/scutil --dns" and gives what it wrote. It has no
// argument: no caller can change the program, the list, the environment or the
// limits. An error means the report is not whole and must not be used.
func ScutilDNS() ([]byte, error) {
	return scutilRun(context.Background(), vetSealedBinary, scutilStart)
}

// scutilRun checks the program, starts it with the fixed list, and refuses an
// output that is cut or longer than scutilMaxOutput.
func scutilRun(ctx context.Context, vet func(path string) error, start scutilStarter) ([]byte, error) {
	if err := vet(scutilBinary); err != nil {
		return nil, err
	}
	out, cut, err := start(ctx, append([]string(nil), scutilArgs...))
	if err != nil {
		return nil, err
	}
	if cut || len(out) > scutilMaxOutput {
		return nil, errors.New("root: scutil wrote more than the limit")
	}
	return out, nil
}

var errScutilExit = errors.New("root: scutil did not end well")

func scutilExit(code int) error { return fmt.Errorf("%w (status %d)", errScutilExit, code) }
