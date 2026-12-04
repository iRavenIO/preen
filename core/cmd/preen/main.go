// Command preen is a cleaner for developer machines.
package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/access"
	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/disk"
	"gitlab.com/koushamad/preen/core/engine"
	"gitlab.com/koushamad/preen/core/memory/appkit"
	"gitlab.com/koushamad/preen/core/trash/recycle"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

// Exit codes.
const (
	exitOK     = 0
	exitError  = 1
	exitUsage  = 2 // wrong usage, or an --item that names nothing
	exitFailed = 3 // a clean --apply run had failed items
	// exitDeclined is the answer "no" to the typed count of a permanent delete.
	exitDeclined = 3
)

// Full Disk Access answers of the probe.
const (
	fdaGranted = access.FDAGranted
	fdaDenied  = access.FDADenied
	fdaUnknown = access.FDAUnknown
)

// Answers of the location probe.
const (
	locReadable    = access.LocReadable
	locNotReadable = access.LocNotReadable
	locNotPresent  = access.LocNotPresent
)

// app is what every command works with. Tests replace the fields they need.
type app struct {
	newEngine func() (*engine.Engine, error)
	// newRootEngine builds the root engine for sudo preen root scan, clean,
	// moves, restore and finish. It refuses unless the program runs as root.
	newRootEngine func() (*engine.RootEngine, error)
	// rootLogDir opens root's log folder at its fixed place and says where it
	// is. A test replaces it.
	rootLogDir func() (string, error)
	stdin      io.Reader
	// rd is the one buffered reader of stdin, made when the first answer is
	// read, so that no two questions each take part of the input.
	rd *bufio.Reader
	// lineMu guards lineCh: the one read of stdin that may be waiting for the
	// answer to a Force Quit question. Only one read is ever in flight, so a
	// question that timed out cannot take the answer of the next one.
	lineMu sync.Mutex
	lineCh chan stampedLine
	// clock tells the time; nil means time.Now. Tests replace it.
	clock func() time.Time
	// quitTimedOut is set when a question about an app that stayed ran out of
	// time; guarded by lineMu.
	quitTimedOut bool
	stdout       io.Writer
	stderr       io.Writer
	version      string
	isTerminal   func(io.Reader) bool
	// isTerminalOut reports whether a writer is a terminal. The stages of a slow
	// scan are printed to stderr only when it is.
	isTerminalOut func(io.Writer) bool
	// probeFDA reports fdaGranted, fdaDenied or fdaUnknown.
	probeFDA func() string
	// probeLocation reports locReadable, locNotReadable or locNotPresent for
	// a folder, by opening it for listing.
	probeLocation func(path string) string
	// flushInput throws away what was typed and not yet read from the terminal
	// that r is, so that a count typed ahead cannot answer a later question.
	flushInput func(r io.Reader)
	// isRoot reports whether the process runs as root, which emptying the file
	// cache needs.
	isRoot func() bool
	// freeSpace returns the free space of the volume that holds path.
	freeSpace func(path string) (raw, withPurgeable int64, err error)
	// titles gives a group its display name. It is set once an engine exists.
	titles func(id string) string
	// cat is the catalogue of the engine, set with titles. The scan text asks
	// it which tool an entry's command belongs to.
	cat *catalogue.Catalogue
	ctx context.Context
}

// commands holds the constructors of the sub commands. Each command file
// adds its own in init().
var commands []func(*app) *cobra.Command

// exitCode is an error that carries the process exit code. A nil err means
// the message was already printed.
type exitCode struct {
	code int
	err  error
}

func (e *exitCode) Error() string {
	if e.err == nil {
		return fmt.Sprintf("exit %d", e.code)
	}
	return e.err.Error()
}

func (e *exitCode) Unwrap() error { return e.err }

func usageErr(format string, args ...any) error {
	return &exitCode{exitUsage, fmt.Errorf(format, args...)}
}

func newApp(stdin io.Reader, stdout, stderr io.Writer) *app {
	return &app{
		newEngine:     func() (*engine.Engine, error) { return engine.New(engine.Options{Recycler: recycle.Default()}) },
		newRootEngine: engine.NewRoot,
		rootLogDir:    openRootLogDir,
		stdin:         stdin,
		stdout:        stdout,
		stderr:        stderr,
		version:       version,
		isTerminal:    stdinIsTerminal,
		isTerminalOut: writerIsTerminal,
		probeFDA:      access.ProbeFDA,
		probeLocation: access.ProbeLocation,
		flushInput:    flushTerminalInput,
		isRoot:        func() bool { return os.Geteuid() == 0 },
		freeSpace:     disk.Free,
		ctx:           context.Background(),
	}
}

// flushTerminalInput discards the pending input of a terminal (tcflush with
// TCIFLUSH). It does nothing for anything that is not one.
func flushTerminalInput(r io.Reader) {
	f, ok := r.(*os.File)
	if !ok {
		return
	}
	// TIOCFLUSH takes the queues to flush; FREAD is the input queue.
	_ = unix.IoctlSetPointerInt(int(f.Fd()), unix.TIOCFLUSH, 1 /* FREAD */)
}

func stdinIsTerminal(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	_, err := unix.IoctlGetTermios(int(f.Fd()), unix.TIOCGETA)
	return err == nil
}

func writerIsTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	_, err := unix.IoctlGetTermios(int(f.Fd()), unix.TIOCGETA)
	return err == nil
}

func (a *app) engine() (*engine.Engine, error) {
	e, err := a.newEngine()
	if err != nil {
		return nil, fmt.Errorf("cannot start the engine: %w", err)
	}
	a.titles = e.Catalogue().GroupTitle
	a.cat = e.Catalogue()
	return e, nil
}

func (a *app) root() *cobra.Command {
	root := &cobra.Command{
		Use:   "preen",
		Short: "A cleaner for developer machines",
		Long: "A cleaner for developer machines.\n\nMemory: preen memory shows the figures and the biggest consumers, preen memory quit NAME asks\none app to quit, sudo preen memory free empties the file cache. " + memoryFormulas +
			"\n\nNetwork: preen net lists the connections of your apps by app, with country and port; --watch repeats every 2 seconds." +
			"\n\nStartup (new): preen startup lists what starts by itself; preen startup disable, enable and remove NAME change one item, as a dry run unless --apply." +
			"\n\nAdministrator work: sudo preen root scan and clean look at and clean the system's own places, and restore, finish and moves follow what they moved; sudo preen root free, remove-system-file, stop-daemon, disable-daemon and enable-daemon are single actions, each also with --dry-run.",
		Version:       a.version,
		SilenceUsage:  true,
		SilenceErrors: true,
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				return usageErr("unknown command %q for %q", args[0], cmd.CommandPath())
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Fprint(a.stderr, cmd.UsageString())
			return &exitCode{exitUsage, nil}
		},
	}
	root.SetVersionTemplate("preen {{.Version}}\n")
	root.SetIn(a.stdin)
	root.SetOut(a.stdout)
	root.SetErr(a.stderr)
	root.CompletionOptions.DisableDefaultCmd = true
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return &exitCode{exitUsage, err}
	})
	for _, mk := range commands {
		root.AddCommand(mk(a))
	}
	return root
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	return runContext(context.Background(), args, stdin, stdout, stderr)
}

func runContext(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	a := newApp(stdin, stdout, stderr)
	a.ctx = ctx
	return a.execute(args)
}

// execute runs the root command and turns its error into an exit code.
func (a *app) execute(args []string) int {
	root := a.root()
	root.SetArgs(args)
	err := root.ExecuteContext(a.ctx)
	if err == nil {
		return exitOK
	}
	var ec *exitCode
	if errors.As(err, &ec) {
		if ec.err != nil {
			fmt.Fprintf(a.stderr, "preen: %v\n", ec.err)
		}
		return ec.code
	}
	fmt.Fprintf(a.stderr, "preen: %v\n", err)
	return exitError
}

// installAppKit gives package memory the system's application layer (quit, app
// kinds) for the person's program. Under sudo (`sudo preen root ...`) the
// program runs as root and gets none: root never asks the person's apps to quit.
func installAppKit(euid int, install func()) {
	if euid != 0 {
		install()
	}
}

func main() {
	installAppKit(os.Geteuid(), appkit.Install)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := runContext(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
