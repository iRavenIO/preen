package main

import (
	"context"
	"errors"
	"slices"

	"github.com/iRavenIO/preen/core/datafile"
	"github.com/iRavenIO/preen/core/firewall"
	"github.com/iRavenIO/preen/core/helper"
	"github.com/iRavenIO/preen/core/records"
)

// dataInstall makes the receiver of new data files. Every install goes into
// root's log, so an engine that has none gives no receiver.
func dataInstall(d deps, eng helper.Engine, logDir string, fw fwService) (*helper.DataInstall, error) {
	log, ok := eng.(interface{ Records() *records.Store })
	if !ok {
		return nil, errors.New("there is no log to write to")
	}
	home, err := rootHome(logDir)
	if err != nil {
		return nil, err
	}
	return helper.NewDataInstall(helper.DataConfig{Home: home, Places: d.dataPlaces, Version: dataVersion(d.version),
		Record: log.Records().AppendRoot, Preen: selfUpdater(d, home),
		Reload: func(ctx context.Context, kind string) error { return reloadData(ctx, fw, d.cities, kind) }})
}

// reloadData makes the running parts use the new file of a kind. The malware
// rules need nothing: each scan reads them, and the monitor's checks look for
// changed rule files by themselves. An error says that not all of
// the new data is in use: pf loads its tables one after another.
func reloadData(ctx context.Context, fw fwService, cities *cityWatch, kind string) error {
	switch {
	case kind == datafile.GeoCityKind:
		if cities == nil {
			return nil
		}
		cities.get()
		if p := cities.Problem(); p != "" {
			return errors.New(p)
		}
		if fw == nil {
			return nil
		}
		return applyAgain(ctx, fw, usesCity)
	case kind == datafile.GeoIPKind:
		reloadRootGeo()
		if fw == nil {
			return nil
		}
		return applyAgain(ctx, fw, usesCountry)
	case kind == datafile.GeoMapKind, kind == datafile.GeoShapesKind:
		reloadRootGeo()
	case datafile.IsBlocklistKind(kind) && fw != nil:
		_, err := fw.Refresh(ctx)
		return err
	}
	return nil
}

// applyAgain sets pf again when uses says the rules in force need the new data.
// Refresh does it only while the firewall needs host names. Else Reapply does.
func applyAgain(ctx context.Context, fw fwService, uses func(firewall.State) bool) error {
	if fw.NeedsNames() {
		_, err := fw.Refresh(ctx)
		return err
	}
	v, err := fw.View()
	if err != nil {
		return err
	}
	if !v.State.Enabled || !uses(v.State) {
		return nil
	}
	if v, err = fw.Reapply(ctx); err != nil {
		return err
	}
	if v.ApplyError != "" {
		return errors.New(v.ApplyError)
	}
	return nil
}

func usesCity(st firewall.State) bool {
	return slices.ContainsFunc(st.Rules, func(r firewall.Rule) bool { return r.Kind == firewall.KindCity && !r.Off })
}

func usesCountry(st firewall.State) bool {
	if slices.ContainsFunc(st.Rules, func(r firewall.Rule) bool { return r.Kind == firewall.KindCountry && !r.Off }) {
		return true
	}
	return slices.ContainsFunc(firewall.ListIDs(), func(id string) bool {
		_, geography := firewall.GeographyList(id)
		return geography && st.ListOn(id)
	})
}
