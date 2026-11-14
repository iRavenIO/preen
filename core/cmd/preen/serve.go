package main

import (
	"context"
	"io"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"gitlab.com/koushamad/preen/core/serve"
)

func init() { commands = append(commands, newServeCmd) }

func newServeCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "serve",
		Short: "Serve the engine to the app: JSON lines on stdin and stdout",
		Long: "Serve reads one JSON request per line on stdin and writes one JSON event\n" +
			"per line on stdout. It is what the app starts. Diagnostics go to stderr.",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			// A write to a closed stdout must return an error, not kill the
			// process, so that a run in progress can log its remaining items
			// and its run line. Only serve does this; the other commands keep
			// the default on a closed pipe.
			signal.Ignore(syscall.SIGPIPE)
			eng, err := a.engine()
			if err != nil {
				return err
			}
			ctx := a.ctx
			if ctx == nil {
				ctx = context.Background()
			}
			in := a.stdin
			if in == nil {
				in = eofReader{}
			}
			return serve.Run(ctx, eng, a.version, endOnDone(ctx, in), a.stdout, a.stderr)
		},
	}
}

type eofReader struct{}

func (eofReader) Read([]byte) (int, error) { return 0, io.EOF }

// endOnDone makes a read end when ctx is done, so that a signal stops the
// server even while stdin is quiet. The goroutine that reads r may stay
// blocked in it until the process exits, which happens right after.
func endOnDone(ctx context.Context, r io.Reader) io.Reader {
	if ctx.Done() == nil {
		return r
	}
	type chunk struct {
		data []byte
		err  error
	}
	req := make(chan int)
	res := make(chan chunk)
	go func() {
		for {
			var n int
			select {
			case n = <-req:
			case <-ctx.Done():
				return
			}
			buf := make([]byte, n)
			k, err := r.Read(buf)
			select {
			case res <- chunk{buf[:k], err}:
			case <-ctx.Done():
				return
			}
		}
	}()
	return readerFunc(func(p []byte) (int, error) {
		select {
		case <-ctx.Done():
			return 0, io.EOF
		case req <- len(p):
		}
		select {
		case <-ctx.Done():
			return 0, io.EOF
		case c := <-res:
			return copy(p, c.data), c.err
		}
	})
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }
