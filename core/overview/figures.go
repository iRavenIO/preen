package overview

import "gitlab.com/koushamad/preen/core/scanner"

// Figures are the numbers on a step's result line (design section 3.3). The
// window and the command line word them; neither computes them. Exactly one
// of the four parts is set, by the kind of step.
type Figures struct {
	Storage *StorageFigures `json:"storage,omitempty"`
	Apps    *AppsFigures    `json:"apps,omitempty"`
	Memory  *MemoryFigures  `json:"memory,omitempty"`
	Startup *StartupFigures `json:"startup,omitempty"`
}

// StorageFigures: ready, worth a look, blocked, unreadable and no access, for
// one storage module.
type StorageFigures struct {
	Ready          Count `json:"ready"`
	Look           Count `json:"look"`
	Blocked        Count `json:"blocked"`
	Unreadable     Count `json:"unreadable"`
	Unremovable    Count `json:"unremovable"`
	NoAccessGroups int   `json:"no_access_groups"`
}

// AppsFigures: installed apps, unused apps, leftovers and the index problem.
type AppsFigures struct {
	Installed       int    `json:"installed"`
	Unused          Count  `json:"unused"`
	NoDate          int    `json:"no_date"`
	Leftovers       Count  `json:"leftovers"`
	IndexIncomplete string `json:"index_incomplete,omitempty"`
}

// MemoryFigures: pressure, the estimate and how many apps it covers.
type MemoryFigures struct {
	Pressure string `json:"pressure,omitempty"`
	Estimate uint64 `json:"estimate"`
	Apps     int    `json:"apps"`
	Unread   int    `json:"unread"`
}

// StartupFigures: rows, rows on, broken rows and how many of those can be
// acted on.
type StartupFigures struct {
	Rows       int `json:"rows"`
	On         int `json:"on"`
	Broken     int `json:"broken"`
	Actionable int `json:"actionable"`
	Removable  int `json:"removable"`
}

// StepFigures gives the figures of one step by its id: a storage module, the
// applications module, memory or startup. An id that is none of them gives
// empty Figures.
func StepFigures(in Input, id string) Figures {
	switch {
	case inList(StorageModules, id):
		s := summarizeStorage(in, []string{id})
		return Figures{Storage: &StorageFigures{
			Ready:          Count{s.Ready.Items, s.Ready.Size},
			Look:           Count{s.Look.Items, s.Look.Size},
			Blocked:        Count{s.Blocked.Items, s.Blocked.Size},
			Unreadable:     s.Unreadable,
			Unremovable:    s.Unremovable,
			NoAccessGroups: len(s.NoAccess),
		}}
	case id == appsModule:
		a := summarizeApps(in)
		return Figures{Apps: &AppsFigures{Installed: a.Installed, Unused: Count{a.UnusedCount, a.UnusedSize},
			NoDate: a.NoDateCount, Leftovers: a.Leftovers, IndexIncomplete: a.IndexIncomplete}}
	case id == StepMemory:
		m := summarizeMemory(in)
		return Figures{Memory: &MemoryFigures{Pressure: m.Pressure, Estimate: m.Estimate, Apps: len(m.Apps), Unread: m.Unread}}
	case id == StepStartup:
		s := summarizeStartup(in)
		return Figures{Startup: &StartupFigures{Rows: s.Rows, On: s.On, Broken: s.BrokenCount,
			Actionable: s.BrokenActionable, Removable: s.RemovableCount}}
	}
	return Figures{}
}

// stepsOut lists every step of the Overview with its state and figures: the
// five modules and memory and startup, in the order of design 3.1. A step the
// scan did not run (Files is not ready) is left out unless it has a record.
func stepsOut(in Input) []StepOut {
	ids := append(append([]string{}, StorageModules...), appsModule, StepMemory, StepStartup)
	for _, r := range in.Steps {
		if !inList(ids, r.ID) {
			ids = append(ids[:len(ids)-2], append([]string{r.ID}, ids[len(ids)-2:]...)...)
		}
	}
	out := []StepOut{}
	for _, id := range ids {
		rec, ok := stepRecord(in, id)
		o := StepOut{ID: id, Figures: StepFigures(in, id)}
		switch {
		case ok:
			o.State = rec.State
			if rec.Err != nil {
				o.Error = rec.Err.Error()
			}
		case id == StepMemory:
			o.State, o.Error = stateOf(in, id, in.Memory != nil, in.MemoryErr), errText(in.MemoryErr)
		case id == StepStartup:
			o.State, o.Error = stateOf(in, id, in.Startup != nil, in.StartupErr), errText(in.StartupErr)
		default:
			o.State = scanner.StepWaiting
			for _, it := range in.Items {
				if it.Module == id {
					o.State = scanner.StepDone
					break
				}
			}
		}
		out = append(out, o)
	}
	return out
}
