package updates

// The three programs of the system that an update needs: ditto unpacks and
// copies, hdiutil opens a disk image, spctl asks Gatekeeper. Each runs through
// package owner by its one path, with fixed arguments, no shell, an empty
// environment, nothing on standard input, a time limit and bounded output.

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/owner"
	"github.com/iRavenIO/preen/core/plistx"
)

const (
	ditto   = "/usr/bin/ditto"
	hdiutil = "/usr/bin/hdiutil"
	spctl   = "/usr/sbin/spctl"

	// unpackLimit is for one program that reads a whole archive or app.
	unpackLimit = 10 * time.Minute
	// shortLimit is for a program that only asks or lets go.
	shortLimit = 2 * time.Minute
)

var errTool = errors.New("updates: a system tool failed")

// toolRun runs one program. It gives standard output, and an error when the
// program did not end by itself with status 0 and its whole output.
type toolRun func(ctx context.Context, limit time.Duration, path string, args ...string) ([]byte, error)

func runTool(ctx context.Context, limit time.Duration, path string, args ...string) ([]byte, error) {
	b, err := owner.Resolve(catalogue.Tool{ID: "updates", Binaries: []string{path}})
	if err != nil {
		return nil, errTool
	}
	out, err := owner.Run(ctx, b, args, []string{}, limit, owner.ListLimit)
	if err != nil || out.Exit != 0 || out.TimedOut || out.Canceled || out.Signaled || out.StdoutCut {
		return nil, errTool
	}
	return out.Stdout, nil
}

// entities are the parts of one image, as attach and info list them.
type entities struct {
	devices []string
	mounts  []string
}

func entitiesOf(m map[string]any) entities {
	var e entities
	list, _ := m["system-entities"].([]any)
	for _, v := range list {
		one, _ := v.(map[string]any)
		if d, _ := one["dev-entry"].(string); strings.HasPrefix(d, "/dev/disk") {
			e.devices = append(e.devices, d)
		}
		if p, _ := one["mount-point"].(string); p != "" {
			e.mounts = append(e.mounts, p)
		}
	}
	return e
}

func plistDict(data []byte) (map[string]any, error) {
	v, err := plistx.Parse(data)
	if err != nil {
		return nil, errTool
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errTool
	}
	return m, nil
}

// hasLicence says whether the image wants a licence accepted, which only the
// person can do. -stdinpass keeps an encrypted image from asking in a window:
// it reads an empty password.
func hasLicence(ctx context.Context, run toolRun, image string) (bool, error) {
	out, err := run(ctx, shortLimit, hdiutil, "imageinfo", "-plist", "-stdinpass", image)
	if err != nil {
		return false, err
	}
	m, err := plistDict(out)
	if err != nil {
		return false, err
	}
	p, _ := m["Properties"].(map[string]any)
	yes, _ := p["Software License Agreement"].(bool)
	return yes, nil
}

// attach mounts the image read only and out of sight, in new folders below
// under, and gives the mount points. The caller lets the image go with letGo,
// also after an error.
func attach(ctx context.Context, run toolRun, image, under string) ([]string, error) {
	out, err := run(ctx, unpackLimit, hdiutil, "attach", "-readonly", "-nobrowse", "-noautoopen", "-stdinpass",
		"-plist", "-mountrandom", under, image)
	if err != nil {
		return nil, err
	}
	m, err := plistDict(out)
	if err != nil {
		return nil, err
	}
	var mounts []string
	for _, p := range entitiesOf(m).mounts {
		if strings.HasPrefix(p, under+"/") {
			mounts = append(mounts, p)
		}
	}
	return mounts, nil
}

// letGo detaches every mounted image whose file is below folder. It asks the
// system which those are, so it works also when an attach was cut off. It does
// not end with ctx.
func letGo(ctx context.Context, run toolRun, folder string) error {
	ctx = context.WithoutCancel(ctx)
	out, err := run(ctx, shortLimit, hdiutil, "info", "-plist")
	if err != nil {
		return err
	}
	m, err := plistDict(out)
	if err != nil {
		return err
	}
	images, _ := m["images"].([]any)
	var failed error
	for _, v := range images {
		one, _ := v.(map[string]any)
		file, _ := one["image-path"].(string)
		if !strings.HasPrefix(file, folder+"/") {
			continue
		}
		// The whole disk has the shortest name, and takes its parts with it.
		var disk string
		for _, d := range entitiesOf(one).devices {
			if disk == "" || len(d) < len(disk) {
				disk = d
			}
		}
		if disk == "" {
			continue
		}
		if _, err := run(ctx, shortLimit, hdiutil, "detach", disk); err != nil {
			if _, err := run(ctx, shortLimit, hdiutil, "detach", disk, "-force"); err != nil {
				failed = err
			}
		}
	}
	return failed
}
