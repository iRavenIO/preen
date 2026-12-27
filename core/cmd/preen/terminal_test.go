//go:build preentest

package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/helper/floor"
	"github.com/iRavenIO/preen/core/scanner"
)

// pasted is a terminal with lines that wait in it, and one that is typed after
// the next flush.
type pasted struct {
	waiting string
	typed   []string
}

func (p *pasted) flush(io.Reader) {
	p.waiting = ""
	if len(p.typed) > 0 {
		p.waiting, p.typed = p.typed[0], p.typed[1:]
	}
}

func (p *pasted) Read(b []byte) (int, error) {
	if p.waiting == "" {
		return 0, io.EOF
	}
	n := copy(b, p.waiting)
	p.waiting = p.waiting[n:]
	return n, nil
}

func TestNoQuestionIsAnsweredByWhatWasTypedBeforeIt(t *testing.T) {
	// "yes" is pasted together with the first answer, so before the second
	// question; "no" is typed after it.
	p := &pasted{typed: []string{"y\nyes\n", "no\n"}}
	a := &app{stdin: p, stderr: io.Discard, flushInput: p.flush}
	if !a.ask("first? ", "y") {
		t.Fatal("the first answer was not read")
	}
	if a.ask("second? ", "yes") {
		t.Fatal("a line typed before the question answered it")
	}
}

func TestCtrlCEndsAQuestionWithNoAnswer(t *testing.T) {
	in, w := io.Pipe()
	defer w.Close()
	ctx, stop := context.WithCancel(context.Background())
	a := &app{stdin: in, stderr: io.Discard, ctx: ctx}
	time.AfterFunc(20*time.Millisecond, stop)
	done := make(chan bool, 1)
	go func() {
		_, ok := a.answer()
		done <- ok
	}()
	select {
	case ok := <-done:
		if ok {
			t.Fatal("a stopped question has an answer")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the question still waits")
	}
}

func TestEndOfInputIsNoAnswer(t *testing.T) {
	a := &app{stdin: strings.NewReader("yes"), stderr: io.Discard}
	if a.ask("sure? ", "yes") {
		t.Fatal("a line that was not ended is an answer")
	}
	it := scanner.Item{ID: "a", Path: "/x/y", Risk: catalogue.RiskNeverAuto}
	a = &app{stdin: strings.NewReader(""), stderr: &bytes.Buffer{}, isTerminal: func(io.Reader) bool { return true }}
	if got := a.confirm(func(string) (scanner.Item, bool) { return it, true }, []string{it.ID}, true, nil); len(got) != 0 {
		t.Fatalf("confirmed %v", got)
	}
}

func TestCtrlCAtConfirmStopsTheRun(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	stop()
	it := scanner.Item{ID: "a", Path: "/x/y", Risk: catalogue.RiskNeverAuto}
	a := &app{stdin: strings.NewReader("y\n"), stderr: &bytes.Buffer{}, ctx: ctx, isTerminal: func(io.Reader) bool { return true }}
	got := a.confirm(func(string) (scanner.Item, bool) { return it, true }, []string{it.ID}, true, nil)
	if len(got) != 0 || !a.stopped {
		t.Fatalf("confirmed %v, stopped %v", got, a.stopped)
	}
}

func TestFirewallStatusNamesOwnListsThatAreOn(t *testing.T) {
	fwWorld(t)
	fwSave(t, fwOneRule())
	root := opts{root: true}
	file := listFileOf(t, "0.0.0.0 ads.example\n")
	if r := runCmd(t, root, "firewall", "list", "import", file, "--apply"); r.code != exitOK {
		t.Fatalf("import: %d %q", r.code, r.err)
	}
	r := runCmd(t, root, "firewall", "status")
	if r.code != exitOK || !strings.Contains(r.stdout, `(your block list "ads"): on, 1 names`) || strings.Contains(r.stdout, "Lists on: none") {
		t.Fatalf("status: %d %q %q", r.code, r.stdout, r.err)
	}
}

func TestForgetHelperFloorDryRunLooksForTheFile(t *testing.T) {
	rootWorld(t)
	dir := rootLogOf(t)
	r := runCmd(t, opts{root: true}, "root", "forget-helper-floor", "--dry-run")
	if r.code != exitOK || !strings.Contains(r.stdout, "there is no such record") {
		t.Fatalf("without a file: %d %q %q", r.code, r.stdout, r.err)
	}
	if _, err := floor.Apply(dir, 700); err != nil {
		t.Fatal(err)
	}
	r = runCmd(t, opts{root: true}, "root", "forget-helper-floor", "--dry-run")
	if r.code != exitOK || !strings.Contains(r.stdout, "it would remove") {
		t.Fatalf("with a file: %d %q %q", r.code, r.stdout, r.err)
	}
	if _, err := os.Lstat(filepath.Join(dir, floor.File)); err != nil {
		t.Fatal("a dry run removed the file")
	}
}
