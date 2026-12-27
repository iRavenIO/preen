//go:build preentest

package helper

import (
	"context"
	"encoding/base64"
	"slices"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/root"
	"github.com/iRavenIO/preen/core/wifi"
)

func forgetRequest(device string, names ...string) string {
	q := make([]string, len(names))
	for i, n := range names {
		q[i] = `"` + base64.StdEncoding.EncodeToString([]byte(n)) + `"`
	}
	return `{"id":"w","op":"wifi_forget","device":"` + device + `","networks":[` + strings.Join(q, ",") + `]}`
}

func TestWifiForgetRefusesBadRequests(t *testing.T) {
	e := newEnv(t)
	e.start()
	c := e.dial(501)
	many := make([]string, 101)
	for i := range many {
		many[i] = "n"
	}
	for _, raw := range []string{
		forgetRequest("en1; rm", "SecretPlace"),
		forgetRequest("lo0", "SecretPlace"),
		forgetRequest("en1", "-SecretPlace"),
		forgetRequest("en1", "Secret\nPlace"),
		forgetRequest("en1", strings.Repeat("P", 33)),
		forgetRequest("en1", many...),
		forgetRequest("en1"),
		`{"op":"wifi_forget","device":"en1","networks":["not base64!"]}`,
		`{"op":"wifi_forget","device":"en1"}`,
		`{"op":"wifi_forget","device":"en1","networks":["aG9tZQ=="],"args":["-setairportpower"]}`,
	} {
		m := e.call(c, raw)
		wantErr(t, m, CodeBadRequest)
		if strings.Contains(m["message"].(string), "Place") {
			t.Errorf("the error names a network: %v", m)
		}
	}
	if n := e.fe.count("wifi_forget"); n != 0 {
		t.Fatalf("the engine was asked %d times", n)
	}
}

func TestWifiForgetAnswersStatesAndNoName(t *testing.T) {
	e := newEnv(t)
	var got []string
	e.fe.wifi = func(_ context.Context, device string, names []string) (root.WifiResult, error) {
		got = append([]string{device}, names...)
		return root.WifiResult{States: []string{wifi.StateGone, wifi.StateStillHere}}, nil
	}
	e.start()
	m := e.call(e.dial(501), forgetRequest("en1", " Cafe ", "Home"))
	wantType(t, m, "wifi_forget_done")
	if !slices.Equal(got, []string{"en1", " Cafe ", "Home"}) || len(m["states"].([]any)) != 2 || len(m) != 3 {
		t.Fatalf("engine got %q, reply %v", got, m)
	}
}

func TestWifiForgetStopsWhenTheClientGoes(t *testing.T) {
	e := newEnv(t)
	started, ended := make(chan struct{}), make(chan error, 1)
	e.fe.wifi = func(ctx context.Context, _ string, _ []string) (root.WifiResult, error) {
		close(started)
		<-ctx.Done()
		ended <- ctx.Err()
		return root.WifiResult{}, ctx.Err()
	}
	e.start()
	c := e.dial(501)
	go func() { _, _, _ = c.Call([]byte(forgetRequest("en1", "Home"))) }()
	<-started
	c.Close()
	waitFor(t, "the run to be stopped", func() bool { return len(ended) == 1 })
}
