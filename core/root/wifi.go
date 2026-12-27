package root

import (
	"context"
	"errors"
	"fmt"

	"github.com/iRavenIO/preen/core/wifi"
)

// ActionWifiForget is the line of one forgetting of Wi-Fi networks.
const ActionWifiForget = "wifi-forget"

// WifiResult is the result of one forgetting. States holds one of the states of
// package wifi for each name asked for, in the order asked.
type WifiResult struct {
	Result
	States []string
}

// WifiForgetFor forgets networks of the Wi-Fi device for the person p
// (wifi.Forget). A request that is refused or cannot be read runs nothing. No
// network name goes into a line of the log, the result or an error: a name
// tells where a person was. A line holds counts only.
func WifiForgetFor(ctx context.Context, log Logger, p Person, device string, names []string) (WifiResult, error) {
	return wifiForget(ctx, log, device, names, func(r *run) (Person, bool, error) { r.fixed = &p; return r.gate() })
}

func wifiForget(ctx context.Context, log Logger, device string, names []string, gate func(*run) (Person, bool, error)) (WifiResult, error) {
	if log == nil {
		return WifiResult{}, errors.New("root: no log to write to")
	}
	if err := ctx.Err(); err != nil {
		return WifiResult{}, err
	}
	r := newRun(log, ActionWifiForget, "", "", "")
	if _, ok, err := gate(r); !ok {
		return WifiResult{Result: r.res}, err
	}
	for _, path := range []string{wifi.Networksetup, wifi.Ipconfig} {
		if err := wifiVet(path); err != nil {
			res, err := r.refuse(ReasonNotSealed, err.Error())
			return WifiResult{Result: res}, err
		}
	}
	asked := false
	states, err := wifi.Forget(ctx, device, names, func() error {
		ok, err := r.asked()
		asked = ok
		return err
	})
	if err != nil {
		var res Result
		var logErr error
		switch {
		case errors.Is(err, ErrLog):
			res, logErr = r.res, err
		case errors.Is(err, wifi.ErrRefused):
			res, logErr = r.refuse("request-refused", err.Error())
		default:
			res, logErr = r.fail(ReasonRunError, err.Error())
		}
		return WifiResult{Result: res}, logErr
	}
	gone := 0
	for _, s := range states {
		if s == wifi.StateGone {
			gone++
		}
	}
	detail := fmt.Sprintf("asked to forget %d, gone %d", len(names), gone)
	var res Result
	switch {
	case gone == len(names):
		res, err = r.end(StateDone, "", detail)
	case !asked:
		res, err = r.refuse("nothing-to-forget", detail)
	default:
		res, err = r.fail("not-all-gone", detail)
	}
	return WifiResult{Result: res, States: states}, err
}
