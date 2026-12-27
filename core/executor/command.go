package executor

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/owner"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/scanner"
)

// Reason codes of command items.
const (
	ReasonCommandFailed   = "command-failed"
	ReasonCommandTimeout  = "command-timeout"
	ReasonCommandNoEffect = "command-no-effect"
	ReasonCommandMismatch = "command-mismatch"
	ReasonLocateMismatch  = "locate-mismatch"
	ReasonLocateFailed    = "locate-failed"
	ReasonToolMissing     = "tool-missing"
	ReasonOwnerNotRunning = "owner-not-running"
)

// stderrTail is how much of the end of stderr goes into the operations log.
const stderrTail = 4 << 10

// atSymlinkNoFollowAny is AT_SYMLINK_NOFOLLOW_ANY: no link in any component of
// the path is followed.
const atSymlinkNoFollowAny = 0x0800

func (r *run) resolve(t catalogue.Tool) (owner.Binary, error) {
	if f := r.e.d.Resolve; f != nil {
		return f(t)
	}
	return owner.Resolve(t)
}

func (r *run) locate(ctx context.Context, t catalogue.Tool) ([]string, error) {
	if f := r.e.d.Locate; f != nil {
		return f(ctx, t)
	}
	return owner.Locate(ctx, t)
}

func (r *run) toolEnv(t catalogue.Tool) ([]string, error) {
	if f := r.e.d.Env; f != nil {
		return f(t)
	}
	return owner.Env(t)
}

func (r *run) start(ctx context.Context, b owner.Binary, args, env []string, timeout time.Duration) (owner.Output, error) {
	if f := r.e.d.Start; f != nil {
		return f(ctx, b, args, env, timeout, owner.LogLimit)
	}
	return owner.Run(ctx, b, args, env, timeout, owner.LogLimit)
}

// command runs one item that is removed by the command of the tool that owns
// it. It never reaches the delete or the Trash code: a command that did not
// remove the item leaves the item where it is.
func (r *run) command(ctx context.Context, a plan.Accepted) Result {
	it := a.Item

	// Policy again, in case the plan was altered.
	if a.Action != plan.ActionCommand || it.Remove != catalogue.RemoveCommand || it.ToolRefuses {
		return r.fail(it, ReasonPolicy)
	}
	switch it.Risk {
	case catalogue.RiskSafe, catalogue.RiskReview, catalogue.RiskNeverAuto:
	default:
		return r.fail(it, ReasonPolicy)
	}
	ent, tool, why := plan.Lookup(r.e.d.Entry, r.e.d.Tool, it)
	if why != "" {
		return r.fail(it, ReasonPolicy)
	}

	// The path rules again.
	if !filepath.IsAbs(it.Path) || filepath.Clean(it.Path) != it.Path {
		return r.skip(it, ReasonProtected)
	}
	homes := plan.Homes{Plain: r.plain, Resolved: r.home}
	inHome, why := plan.CommandPath(r.checker, ent, it.Path, homes)
	if why != "" {
		return r.skip(it, ReasonProtected)
	}
	var dir *fsx.Dir
	target := it.Path // the path looked at after the command, links never followed
	var name string
	if inHome {
		var res *Result
		dir, name, target, res = r.openParent(it)
		if res != nil {
			return *res
		}
		defer dir.Close()
	}
	if _, _, hit := plan.IgnoredBy(it.Path, r.ignored); hit {
		return r.skip(it, ReasonIgnored)
	}

	// Owners, asked now. A command that needs its owner wants it running.
	needsRunning := ent.NeedsRunning
	if needsRunning && len(it.Owners) == 0 {
		return r.fail(it, ReasonPolicy)
	}
	if len(it.Owners) > 0 {
		running, _, err := r.e.d.Owners(it.Owners)
		switch {
		case err != nil:
			return r.skip(it, ReasonOwnerUnknown)
		case needsRunning && !running:
			return r.skip(it, ReasonOwnerNotRunning)
		case !needsRunning && running && !r.assumesOwners(it):
			return r.skip(it, ReasonOwnerRunning)
		}
	}

	// The tool still keeps its data where the item is. Locate is a process
	// with a long timeout, so it runs before the identity check, never
	// between that check and the command.
	if tool.Locate != nil {
		dirs, err := r.locate(ctx, tool)
		switch {
		case err != nil && ctx.Err() != nil:
			return r.skip(it, ReasonCancelled)
		case err != nil:
			return r.skip(it, ReasonLocateFailed)
		case !plan.LocatedIn(dirs, it.Path, homes):
			return r.skip(it, ReasonLocateMismatch)
		}
	}

	// The binary, the command and the environment, built again.
	b, err := r.resolve(tool)
	if err != nil {
		return r.skip(it, ReasonToolMissing)
	}
	if err := plan.SameArgs(ent, it); err != nil {
		return r.fail(it, ReasonCommandMismatch)
	}
	args := append([]string(nil), it.Command...)
	res := r.result(it, Failed, "")
	res.Binary, res.Args = b.Resolved(), args
	env, err := r.toolEnv(tool)
	if err != nil {
		res.Reason, res.Detail = ReasonCommandFailed, "no environment: "+err.Error()
		return res
	}

	// Identity: still the object the scan saw. Nothing slow sits between this
	// check and the start of the command.
	if bad := r.commandIdentity(it, dir, name); bad != nil {
		return *bad
	}
	if r.dryRun {
		res.State = Deleted
		res.Bytes = it.SizeOnDisk
		return res
	}
	// The command can run for minutes, so the line goes down first and an
	// engine that stops during it leaves a trace.
	if err := r.asked(a); err != nil {
		r.logErr = fmt.Errorf("executor: log: %w", err)
		return r.skip(it, ReasonLogFailed)
	}

	out, err := r.start(ctx, b, args, env, tool.Timeout)
	exit := out.Exit
	ran := out.Exit != 0 || out.Signaled || out.TimedOut || out.Canceled || out.Incomplete ||
		len(out.Stdout) > 0 || len(out.Stderr) > 0
	if err != nil && !ran {
		res.Reason = ReasonCommandFailed
		if errors.Is(err, context.Canceled) {
			res.Detail = "cancelled before it started"
		} else {
			res.Detail = "did not run: " + err.Error()
		}
		return res
	}
	res.Exit = &exit
	res.Stderr = tail(out.Stderr, stderrTail)
	switch {
	case out.TimedOut:
		res.Reason, res.Detail = ReasonCommandTimeout, fmt.Sprintf("timed out after %s", tool.Timeout)
	case out.Canceled:
		res.Reason, res.Detail = ReasonCommandFailed, "cancelled"
	case out.Signaled:
		res.Reason, res.Detail = ReasonCommandFailed, "ended by a signal"
	case out.Exit != 0:
		res.Reason, res.Detail = ReasonCommandFailed, fmt.Sprintf("exit status %d", out.Exit)
	case err != nil:
		res.Reason, res.Detail = ReasonCommandFailed, "the command ran, but waiting for it failed: "+err.Error()
	default:
		// The success test is the item being gone, not the exit status.
		var st unix.Stat_t
		switch err := unix.Fstatat(unix.AT_FDCWD, target, &st, atSymlinkNoFollowAny); {
		case errors.Is(err, unix.ENOENT), errors.Is(err, unix.ENOTDIR):
			res.State, res.Reason, res.Bytes = Deleted, "", it.SizeOnDisk
		case err != nil:
			res.Reason, res.Detail = ReasonCommandNoEffect, "the item could not be checked afterwards: "+err.Error()
		default:
			res.Reason, res.Detail = ReasonCommandNoEffect, "the command ended well but the item is still there"
		}
		return res
	}
	// A failed command: say what the item looks like now. The state stays
	// failed, and nothing else is tried.
	res.Detail += "; " + thereNow(target)
	return res
}

// thereNow says whether the item is still at target, for the log.
func thereNow(target string) string {
	var st unix.Stat_t
	switch err := unix.Fstatat(unix.AT_FDCWD, target, &st, atSymlinkNoFollowAny); {
	case err == nil:
		return "the item is still there"
	case errors.Is(err, unix.ENOENT), errors.Is(err, unix.ENOTDIR):
		return "the item is gone"
	default:
		return "the item could not be checked afterwards"
	}
}

// openParent opens the parent folder of an item inside the home, through a
// path with no link in it, as a delete does. It returns the handle, the item's
// name, the resolved path of the item and, on a refusal, the result.
func (r *run) openParent(it scanner.Item) (*fsx.Dir, string, string, *Result) {
	refuse := func(res Result) (*fsx.Dir, string, string, *Result) { return nil, "", "", &res }
	if !strings.HasPrefix(it.Path, r.plain+"/") {
		return refuse(r.skip(it, ReasonProtected))
	}
	resolved := filepath.Join(r.home, strings.TrimPrefix(it.Path, r.plain+"/"))
	parent, name := filepath.Split(resolved)
	parent = filepath.Clean(parent)
	if name == "" || name == "." || name == ".." {
		return refuse(r.skip(it, ReasonProtected))
	}
	dir, err := fsx.OpenRoot(parent)
	if err != nil {
		switch {
		case errors.Is(err, fsx.ErrLink):
			return refuse(r.skip(it, ReasonLink))
		case errors.Is(err, unix.ENOENT):
			return refuse(r.skip(it, ReasonGone))
		case errors.Is(err, unix.ENOTDIR):
			return refuse(r.skip(it, ReasonChanged))
		}
		return refuse(r.fail(it, ReasonOpenFailed))
	}
	if got, err := dir.Path(); err != nil || got != parent {
		dir.Close()
		return refuse(r.skip(it, ReasonProtected))
	}
	switch v := r.checker.CheckResolved(parent); {
	case v.Allowed:
	case v.Reason == paths.ReasonRootEqual, v.Reason == paths.ReasonRootContains, v.Reason == paths.ReasonSubtreeContains:
	default:
		dir.Close()
		return refuse(r.skip(it, ReasonProtected))
	}
	return dir, name, resolved, nil
}

// commandIdentity checks that the item is still the object the scan saw. Inside
// the home that goes through the parent folder; outside it the system is asked
// about the path itself, with no link followed in any component.
func (r *run) commandIdentity(it scanner.Item, dir *fsx.Dir, name string) *Result {
	var id fsx.Identity
	if dir != nil {
		var err error
		id, _, err = dir.Lstat(name)
		if err != nil {
			res := r.fail(it, ReasonOpenFailed)
			if errors.Is(err, unix.ENOENT) {
				res = r.skip(it, ReasonGone)
			}
			return &res
		}
		self, err := dir.Identity()
		if err != nil {
			res := r.fail(it, ReasonOpenFailed)
			return &res
		}
		if id.Dev != parentDevice(self) {
			res := r.skip(it, ReasonOtherDevice)
			return &res
		}
	} else {
		var st unix.Stat_t
		switch err := unix.Fstatat(unix.AT_FDCWD, it.Path, &st, atSymlinkNoFollowAny); {
		case errors.Is(err, unix.ENOENT), errors.Is(err, unix.ENOTDIR):
			res := r.skip(it, ReasonGone)
			return &res
		case errors.Is(err, unix.ELOOP):
			res := r.skip(it, ReasonLink)
			return &res
		case err != nil:
			res := r.fail(it, ReasonOpenFailed)
			return &res
		}
		id = fsx.Identity{
			Dev: uint64(uint32(st.Dev)), Ino: st.Ino, Type: uint32(st.Mode) & unix.S_IFMT,
			Birth: time.Unix(int64(st.Btim.Sec), int64(st.Btim.Nsec)),
		}
	}
	if !sameIdentity(id, it.Identity) {
		res := r.skip(it, ReasonChanged)
		return &res
	}
	return nil
}

// tail returns the last n bytes of b as valid text.
func tail(b []byte, n int) string {
	if len(b) > n {
		b = b[len(b)-n:]
	}
	return strings.ToValidUTF8(string(b), "�")
}
