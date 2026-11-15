package overview

import (
	"sort"
	"strings"
	"time"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/scanner"
)

// Apps is the card "Apps you may not need" and its neighbour, the leftovers
// (design sections 5.1 and 4.2). Nothing in it is ticked.
type Apps struct {
	State scanner.StepState `json:"state"`
	// Installed counts the bundles the scan offered.
	Installed int `json:"installed"`
	// Unused holds the largest apps that qualify, at most AppsShown.
	Unused      []UnusedApp `json:"unused"`
	UnusedCount int         `json:"unused_count"`
	UnusedSize  int64       `json:"unused_size"`
	// NoDateCount counts apps that would qualify if their last-opened date
	// were known. They are never suggested.
	NoDateCount     int    `json:"no_date_count"`
	Leftovers       Count  `json:"leftovers"`
	IndexIncomplete string `json:"index_incomplete,omitempty"`
}

// UnusedApp is one suggested app.
type UnusedApp struct {
	AppKey     string    `json:"app_key"`
	Name       string    `json:"name"`
	BundleID   string    `json:"bundle_id"`
	Size       int64     `json:"size"`
	LastOpened time.Time `json:"last_opened"`
	ViaFinder  bool      `json:"via_finder"`
}

// appSizes sums, for each app key, the size of the bundle and of the parts
// that carry the key. A shared part carries no key of its own and a file of
// an app under /Library is never removed, so neither is counted. In an
// Overview session an app's caches and logs belong to Cleanup, so they are not
// among the items of the module.
func appSizes(items []scanner.Item) map[string]int64 {
	sizes := map[string]int64{}
	for _, it := range items {
		if it.Module != appsModule || it.AppKey == "" || it.Part == scanner.PartSystem {
			continue
		}
		sizes[it.AppKey] += it.SizeOnDisk
	}
	return sizes
}

func isBundle(it scanner.Item) bool {
	return it.Module == appsModule && it.Part == catalogue.PartBundle && it.AppKey != ""
}

func summarizeApps(in Input) Apps {
	a := Apps{Unused: []UnusedApp{}}
	sizes := appSizes(in.Items)
	have := false
	var all []UnusedApp
	for _, it := range in.Items {
		if it.Module == appsModule {
			have = true
		}
		if it.Module == appsModule && it.Group == scanner.GroupLeftovers {
			a.Leftovers.Items++
			a.Leftovers.Size += it.SizeOnDisk
		}
		if !isBundle(it) {
			continue
		}
		a.Installed++
		size := sizes[it.AppKey]
		// Everything but the date: the rules of section 5.1. A blocked bundle
		// (running, unknown, Apple, system extension, no id, another device)
		// is out; the one reason that stays is via-finder, which the scanner
		// reports with an empty Blocked.
		if it.Blocked != "" || it.App == "" || size < UnusedMinSize ||
			it.Risk == catalogue.RiskNeverAuto || apps.IsAppleID(it.App) ||
			(in.Protected != nil && in.Protected(it.App)) {
			continue
		}
		if it.LastUsed.IsZero() {
			a.NoDateCount++
			continue
		}
		if !it.Unused {
			continue
		}
		name := it.AppName
		if name == "" {
			name = it.Title
		}
		all = append(all, UnusedApp{AppKey: it.AppKey, Name: name, BundleID: it.App, Size: size,
			LastOpened: it.LastUsed.UTC(), ViaFinder: it.ViaFinder})
		a.UnusedCount++
		a.UnusedSize += size
	}
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].Size != all[j].Size {
			return all[i].Size > all[j].Size
		}
		if x, y := strings.ToLower(all[i].Name), strings.ToLower(all[j].Name); x != y {
			return x < y
		}
		return all[i].AppKey < all[j].AppKey
	})
	if len(all) > AppsShown {
		all = all[:AppsShown]
	}
	a.Unused = append(a.Unused, all...)
	for _, n := range in.Notes {
		if n.Reason == scanner.ReasonIndexIncomplete && a.IndexIncomplete == "" {
			a.IndexIncomplete = n.Detail
		}
	}
	a.State = stateOf(in, appsModule, have, nil)
	return a
}
