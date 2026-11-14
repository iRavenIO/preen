package owner

import (
	"errors"
	"fmt"
	"strings"

	"gitlab.com/koushamad/preen/core/catalogue"
)

const valuePlaceholder = "{value}"

// CommandArgs returns the entry's arguments with {value} filled in. The value
// must match the entry's pattern as a whole and is never empty, never starts
// with "-", and holds no NUL or newline, whatever the pattern says. It is
// passed as one argument.
func CommandArgs(e catalogue.Entry, value string) ([]string, error) {
	out := make([]string, len(e.Args))
	places := 0
	for i, a := range e.Args {
		if a == valuePlaceholder {
			places++
			out[i] = value
			continue
		}
		out[i] = a
	}
	switch {
	case places > 1:
		return nil, errors.New("owner: more than one {value} argument")
	case places == 0 && value != "":
		return nil, errors.New("owner: the command takes no value")
	case places == 0:
		return out, nil
	}
	switch {
	case value == "":
		return nil, errors.New("owner: the value is empty")
	case strings.HasPrefix(value, "-"):
		return nil, errors.New("owner: the value starts with -")
	case strings.ContainsAny(value, "\x00\n"):
		return nil, errors.New("owner: the value holds a NUL or a newline")
	}
	if strings.Contains(value, "/") {
		for _, seg := range strings.Split(value, "/") {
			if seg == "" || seg == "." || seg == ".." {
				return nil, errors.New("owner: the value has an empty, . or .. segment")
			}
		}
	}
	re := e.ValueRegexp()
	if re == nil {
		return nil, errors.New("owner: the entry has no value pattern")
	}
	if loc := re.FindStringIndex(value); loc == nil || loc[0] != 0 || loc[1] != len(value) {
		return nil, fmt.Errorf("owner: the value does not match the entry's pattern")
	}
	return out, nil
}
