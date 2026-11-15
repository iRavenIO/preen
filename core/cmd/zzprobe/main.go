package main

import (
	"context"
	"fmt"
	"strings"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/memory"
	"gitlab.com/koushamad/preen/core/procs"
)

func main() {
	ctx := context.Background()
	all, err := procs.SnapshotAll()
	fmt.Printf("SnapshotAll: %d processes, unreadable %d, unseen entries %d, err %v\n", len(all.Procs), all.Unreadable, len(all.Unseen), err)
	own, _ := procs.Snapshot()
	fmt.Printf("Snapshot: %d processes, unreadable %d\n", len(own.Procs), own.Unreadable)

	ix, err := apps.Build(ctx)
	if err != nil {
		fmt.Println("index:", err)
		return
	}
	runs := func(a apps.App) bool {
		m, _ := all.Seen([]string{a.Path}, nil)
		return len(m) > 0
	}
	var running, idle []apps.App
	for _, a := range ix.Apps() {
		if !a.Offerable || a.BundleID == "" || strings.HasPrefix(a.BundleID, "com.apple.") || strings.HasPrefix(a.Path, "/System") {
			continue
		}
		if runs(a) {
			running = append(running, a)
		} else {
			idle = append(idle, a)
		}
	}
	fmt.Printf("installed offerable non-Apple apps: %d running, %d not running\n", len(running), len(idle))
	probe := func(label string, a apps.App) {
		def := memory.UninstallApp{Name: a.Name, BundleID: a.BundleID, BundlePath: a.Path, Owners: append([]string{a.BundleID}, a.NestedIDs...)}
		set, err := memory.RunningSet(ctx, def)
		left, err2 := memory.StillRunning(ctx, def)
		code := "none"
		if set.Refusal != nil {
			code = set.Refusal.Reason
		}
		fmt.Printf("%s: RunningSet members=%d applications=%d refusal=%s err=%v | StillRunning count=%d err=%v\n",
			label, len(set.Members), len(set.Applications()), code, err, len(left), err2)
	}
	for i := 0; i < 2 && i < len(idle); i++ {
		probe(fmt.Sprintf("not-running app %d", i+1), idle[i])
	}
	for i, a := range running {
		probe(fmt.Sprintf("running app %d", i+1), a)
	}
}
