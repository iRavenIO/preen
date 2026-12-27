package startup

import (
	"fmt"
	"strings"
)

// Every text in this file was written by hand, in the shapes that the design
// and its research describe. Nothing here is pasted from a real Mac: real
// output of launchctl holds the environment and the arguments of jobs. The
// The token below stands for a secret that such a block may hold.

const secretToken = "TOKEN-7c1f90ab42d3e856"

// listText is the output of "launchctl list": a header and one line per job.
func listText(lines ...string) string {
	return "PID\tStatus\tLabel\n" + strings.Join(lines, "\n") + "\n"
}

// domainText is the output of "launchctl print <domain>" with the given
// service lines, each "pid status label".
func domainText(domain string, services ...string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s = {\n\ttype = login\n\thandle = 501\n\tservice count = %d\n\n\tservices = {\n", domain, len(services))
	for _, s := range services {
		f := strings.Fields(s)
		fmt.Fprintf(&b, "\t\t%8s %6s \t%s\n", f[0], f[1], f[2])
	}
	b.WriteString("\t}\n\n\tendpoints = {\n\t\t\"com.example.port\" = {\n\t\t\tport = 0x1234\n\t\t}\n\t}\n}\n")
	return b.String()
}

// serviceText is the output of "launchctl print <domain>/<label>" for a
// service whose plist is at path. Its arguments and environment blocks hold
// the token.
func serviceText(domain, label, path string, extra ...string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s/%s = {\n\tactive count = 1\n\tpath = %s\n\ttype = LaunchAgent\n\tstate = running\n", domain, label, path)
	for _, e := range extra {
		b.WriteString("\t" + e + "\n")
	}
	b.WriteString("\targuments = {\n\t\t/usr/local/bin/tool\n\t\t--token\n\t\t" + secretToken + "-arg\n\t}\n")
	b.WriteString("\tenvironment = {\n\t\tAPI_KEY => " + secretToken + "-env\n\t\tPATH => /usr/bin\n\t}\n")
	b.WriteString("\tendpoints = {\n\t\t\"x\" = {\n\t\t\tpath = /not/this/one\n\t\t}\n\t}\n}\n")
	return b.String()
}

// appServiceText is the print of a service registered through service
// management.
func appServiceText(domain, label, parent, programID string, extra ...string) string {
	e := []string{"submitted job. ignore execute allowed", "managed_by = com.apple.xpc.ServiceManagement", "parent bundle identifier = " + parent, "program identifier = " + programID, "BTM uuid = 11111111-2222-3333-4444-555555555555"}
	e = append(e, extra...)
	t := serviceText(domain, label, "(submitted by smd.376)", e...)
	return strings.Replace(t, "type = LaunchAgent", "type = Submitted", 1)
}

// disabledText is the output of "launchctl print-disabled" in the shape this
// Mac's launchd prints it: a blank line, the block one tab in, the entries two
// tabs in. over gives label to true for disabled.
func disabledText(over map[string]bool, labels ...string) string {
	var b strings.Builder
	b.WriteString("\n\tdisabled services = {\n")
	for _, l := range labels {
		state := "enabled"
		if over[l] {
			state = "disabled"
		}
		fmt.Fprintf(&b, "\t\t\"%s\" => %s\n", l, state)
	}
	b.WriteString("\t}\n\n")
	return b.String()
}

// oldDisabledText is the same list with the block at the left edge, which the
// parser also reads.
func oldDisabledText(over map[string]bool, labels ...string) string {
	var b strings.Builder
	b.WriteString("disabled services = {\n")
	for _, l := range labels {
		state := "enabled"
		if over[l] {
			state = "disabled"
		}
		fmt.Fprintf(&b, "\t\"%s\" => %s\n", l, state)
	}
	b.WriteString("}\n")
	return b.String()
}

// launchPlistText is an XML property list with the given body.
func launchPlistText(body string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>` + body + `</dict></plist>`
}

func agentPlist(label, program string, extra string) string {
	return launchPlistText(`<key>Label</key><string>` + label + `</string><key>ProgramArguments</key><array><string>` + program + `</string></array>` + extra)
}

// secretPlist holds the token in its arguments, in its environment and in a
// key of no meaning.
func secretPlist(label string) string {
	return launchPlistText(`<key>Label</key><string>` + label + `</string>
<key>ProgramArguments</key><array><string>/usr/local/bin/tunnel</string><string>--token</string><string>` + secretToken + `-arg</string></array>
<key>EnvironmentVariables</key><dict><key>TUNNEL_TOKEN</key><string>` + secretToken + `-env</string></dict>
<key>MadeUpKey</key><string>` + secretToken + `-made</string>
<key>RunAtLoad</key><true/>`)
}
