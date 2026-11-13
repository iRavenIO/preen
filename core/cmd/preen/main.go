// Command preen is a cleaner for developer machines.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"
	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/disk"
	"gitlab.com/koushamad/preen/core/engine"
	"gitlab.com/koushamad/preen/core/paths"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

// Exit codes.
const (
	exitOK     = 0
	exitError  = 1
	exitUsage  = 2 // wrong usage, or an --item that names nothing
	exitFailed = 3 // a clean --apply run had failed items
)

// Full Disk Access answers of the probe.
const (
	fdaGranted = "granted"
	fdaDenied  = "denied"
	fdaUnknown = "unknown"
)

// Answers of the location probe.
const (
	locReadable    = "readable"
	locNotReadable = "not readable"
	locNotPresent  = "not present"
)

// app is what every command works with. Tests replace the fields they need.
type app struct {
	newEngine  func() (*engine.Engine, error)
	stdin      io.Reader
	stdout     io.Writer
	stderr     io.Writer
	version    string
	isTerminal func(io.Reader) bool
	// probeFDA reports fdaGranted, fdaDenied or fdaUnknown.
	probeFDA func() string
	// probeLocation reports locReadable, locNotReadable or locNotPresent for
	// a folder, by opening it for listing.
	probeLocation func(path string) string
	// freeSpace returns the free space of the volume that holds path.
	freeSpace func(path string) (raw, withPurgeable int64, err error)
	ctx       context.Context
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
		newEngine:     func() (*engine.Engine, error) { return engine.New(engine.Options{}) },
		stdin:         stdin,
		stdout:        stdout,
		stderr:        stderr,
		version:       version,
		isTerminal:    stdinIsTerminal,
		probeFDA:      probeFullDiskAccess,
		probeLocation: probeLocation,
		freeSpace:     disk.Free,
		ctx:           context.Background(),
	}
}

func stdinIsTerminal(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	_, err := unix.IoctlGetTermios(int(f.Fd()), unix.TIOCGETA)
	return err == nil
}

// probeFullDiskAccess opens the TCC database for reading and closes it at
// once. The system refuses the open without Full Disk Access. It does not
// touch Desktop, Documents or Downloads, which raise their own prompts.
func probeFullDiskAccess() string {
	p, err := paths.Expand("~/Library/Application Support/com.apple.TCC/TCC.db")
	if err != nil {
		return fdaUnknown
	}
	f, err := os.Open(p)
	switch {
	case err == nil:
		f.Close()
		return fdaGranted
	case errors.Is(err, os.ErrPermission), errors.Is(err, syscall.EPERM):
		return fdaDenied
	}
	return fdaUnknown
}

// probeLocation opens a folder for listing and closes it at once. It never
// reads a file.
func probeLocation(path string) string {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			return locNotPresent
		}
		return locNotReadable
	}
	defer f.Close()
	if _, err := f.Readdirnames(1); err != nil && !errors.Is(err, io.EOF) {
		return locNotReadable
	}
	return locReadable
}

func (a *app) engine() (*engine.Engine, error) {
	e, err := a.newEngine()
	if err != nil {
		return nil, fmt.Errorf("cannot start the engine: %w", err)
	}
	return e, nil
}

func (a *app) root() *cobra.Command {
	root := &cobra.Command{
		Use:           "preen",
		Short:         "A cleaner for developer machines",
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

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := runContext(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
