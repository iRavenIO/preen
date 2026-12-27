package helper

import (
	"errors"
	"fmt"
)

// AppBundleID is the identifier of the app, the one program the helper talks
// to.
const AppBundleID = "dev.koushamad.preen"

// ServiceName is the Mach service name of the helper: the
// label of its launchd plist.
const ServiceName = "dev.koushamad.preen.helper"

// MonitorServiceName is the helper's second Mach service, the one of the
// monitor.
const MonitorServiceName = "dev.koushamad.preen.helper.monitor"

// NetworkServiceName is the helper's third Mach service, the one of the
// network filter.
const NetworkServiceName = "dev.koushamad.preen.helper.network"

// ErrRequirement means the requirement cannot be built from what it was given.
var ErrRequirement = errors.New("helper: no requirement can be built")

// AppRequirement builds the code-signing requirement a client must meet:
// the app's identifier, signed by Apple's chain for Developer ID
// (the two certificate fields are those of Developer ID, so a development
// build of the same team is refused), by the helper's own team, and at least
// the floor's build. team is read from the helper's own signature at start,
// never written in the repo. A floor of 0 leaves the build clause out.
//
// The result is a requirement string for xpc_connection_set_peer_code_signing_requirement.
func AppRequirement(team string, floor uint64) (string, error) {
	return requirementFor(AppBundleID, team, floor)
}

// MonitorRequirement builds the requirement the monitor must meet on its own
// service: the same clauses as AppRequirement, with the monitor's identifier.
func MonitorRequirement(team string, floor uint64) (string, error) {
	return requirementFor(MonitorBundleID, team, floor)
}

// NetworkRequirement builds the requirement the network filter must meet on its
// own service: the same clauses, with the filter's identifier.
func NetworkRequirement(team string, floor uint64) (string, error) {
	return requirementFor(FilterBundleID, team, floor)
}

// requirementFor is the one text of all requirements, so that none can be
// looser than another.
func requirementFor(id, team string, floor uint64) (string, error) {
	if !teamText(team) {
		return "", fmt.Errorf("%w: the team id is not 10 upper-case letters and digits", ErrRequirement)
	}
	s := `identifier "` + id + `"` +
		` and anchor apple generic` +
		` and certificate 1[field.1.2.840.113635.100.6.2.6]` +
		` and certificate leaf[field.1.2.840.113635.100.6.1.13]` +
		` and certificate leaf[subject.OU] = "` + team + `"`
	if floor > 0 {
		s += fmt.Sprintf(` and info[CFBundleVersion] >= "%08d"`, floor)
	}
	return s, nil
}

func teamText(s string) bool {
	if len(s) != 10 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}
