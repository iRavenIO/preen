//go:build preentest

package serve

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/wifi/wifitest"
)

func wifiList(t *testing.T, c *client) (event, []string) {
	t.Helper()
	c.send(`{"type":"wifi_list","request_id":"l"}`)
	e := c.next()
	if e.str("type") != "wifi_list" {
		t.Fatalf("wifi_list answer = %v", e)
	}
	var ids []string
	for _, n := range e["networks"].([]any) {
		ids = append(ids, n.(map[string]any)["id"].(string))
	}
	return e, ids
}

func forget(c *client, ids ...string) {
	b, _ := json.Marshal(map[string]any{"type": "wifi_forget", "request_id": "f", "items": ids})
	c.send(string(b))
}

func wifiCode(t *testing.T, c *client, code string) event {
	t.Helper()
	e := c.next()
	if e.str("type") != "error" || e.str("code") != code {
		t.Fatalf("want error %s, got %v", code, e)
	}
	return e
}

func wifiServer(t *testing.T, names ...string) (*client, *server, *wifitest.Fake) {
	t.Helper()
	f := wifitest.New(t, names...)
	c, s := readyRelay(t, &fakeEngine{store: openStore(t)})
	return c, s, f
}

func TestWifiListSaysWhatItKnows(t *testing.T) {
	c, _, f := wifiServer(t, "Home", "-option")
	e, _ := wifiList(t, c)
	if e.str("device") != "en1" || e.str("note") != wifiInUseUnknown {
		t.Fatalf("%v", e)
	}
	f.Current("Home")
	e, _ = wifiList(t, c)
	rows := e["networks"].([]any)
	home, option := rows[0].(map[string]any), rows[1].(map[string]any)
	if home["current"] != "yes" || home["selectable"] != false || option["current"] != "no" || option["selectable"] != false || e.str("note") != "" {
		t.Fatalf("%v", e)
	}
	f.Set("ports", "Hardware Port: Ethernet\nDevice: en0\n")
	e, _ = wifiList(t, c)
	if e.str("note") != wifiNone || len(e["networks"].([]any)) != 0 {
		t.Fatalf("%v", e)
	}
}

// Without the request that the window sends after the proof of the person,
// and without a helper, nothing reaches the helper and nothing runs.
func TestWifiForgetNeedsAListAHelperAndAFreshId(t *testing.T) {
	c, s, f := wifiServer(t, "Home", "-option")
	forget(c, "w0")
	wifiCode(t, c, codeUnknownList)
	_, ids := wifiList(t, c)
	forget(c, ids[1])
	wifiCode(t, c, codeBadRequest)
	forget(c, ids[0], ids[0])
	wifiCode(t, c, codeBadRequest)
	// An id of another session.
	forget(c, "w0011223344556677-0")
	wifiCode(t, c, codeUnknownList)
	s.now = func() time.Time { return relayT0.Add(wifiLife) }
	forget(c, ids[0])
	wifiCode(t, c, codeUnknownList)
	s.now = func() time.Time { return relayT0 }
	c.send(`{"type":"helper_state","request_id":"hs","state":"none","build":""}`)
	c.next()
	forget(c, ids[0])
	wifiCode(t, c, rcNoHelper)
	if len(f.Removals()) != 0 {
		t.Fatal("serve removed a network")
	}
}

func TestWifiForgetRelaysExactNamesOnce(t *testing.T) {
	c, _, f := wifiServer(t, " Secret Place ", "Home")
	_, ids := wifiList(t, c)
	forget(c, ids[0], ids[1])
	call := nextCall(t, c, "wifi_forget")
	want := []any{base64.StdEncoding.EncodeToString([]byte(" Secret Place ")), base64.StdEncoding.EncodeToString([]byte("Home"))}
	if call.str("device") != "en1" || !slices.Equal(call["networks"].([]any), want) {
		t.Fatalf("%v", call)
	}
	c.send(`{"type":"root_reply","request_id":"r","call":"` + call.str("call") + `","reply":{"id":"` + call.str("call") +
		`","type":"wifi_forget_done","states":["still_there","gone"]}}`)
	done := c.until("wifi_forget_done")
	rows := done[len(done)-1]["results"].([]any)
	if rows[0].(map[string]any)["message"] != wifiStillThere || rows[1].(map[string]any)["state"] != "gone" {
		t.Fatalf("%v", rows)
	}
	forget(c, ids[0])
	wifiCode(t, c, codeUnknownList)
	if len(f.Removals()) != 0 {
		t.Fatal("serve removed a network")
	}
}

func TestWifiForgetFailuresNameNothingAndKeepNothing(t *testing.T) {
	for name, c2 := range map[string]struct{ reply, code, message string }{
		"old helper":      {`"error":"bad-request","message":"unknown op"`, codeWifiFailed, wifiOldHelper},
		"no proof given":  {`"error":"cancelled","message":""`, codeCancelled, ""},
		"answer lost":     {`"error":"no-helper","message":""`, codeWifiFailed, wifiLost},
		"too many states": {`"reply":{"id":"$C","type":"wifi_forget_done","states":["gone","gone"]}`, codeBadReply, wifiLost},
	} {
		t.Run(name, func(t *testing.T) {
			c, s, _ := wifiServer(t, "SecretPlace")
			_, ids := wifiList(t, c)
			forget(c, ids[0])
			call := nextCall(t, c, "wifi_forget")
			c.send(`{"type":"root_reply","request_id":"r","call":"` + call.str("call") + `",` +
				strings.ReplaceAll(c2.reply, "$C", call.str("call")) + `}`)
			e := c.next()
			if e.str("type") != "error" || (c2.message != "" && (e.str("code") != c2.code || e.str("message") != c2.message)) {
				t.Fatalf("%v", e)
			}
			if strings.Contains(e.str("message"), "Secret") {
				t.Errorf("the error names a network: %v", e)
			}
			dir := s.logPath()
			_ = filepath.Walk(filepath.Dir(dir), func(p string, info os.FileInfo, err error) error {
				if err == nil && info.Mode().IsRegular() {
					if b, _ := os.ReadFile(p); bytes.Contains(b, []byte("SecretPlace")) {
						t.Errorf("%s names a network", p)
					}
				}
				return nil
			})
		})
	}
}

// The golden stream of a list and of a forgetting relayed to the helper.
func TestWifiRelayStream(t *testing.T) {
	f := wifitest.New(t, " Cafe \U0001F600", "Home", "-option", "evil\u202ename", "Home")
	f.Current("Home")
	checkRelay(t, "wifi", &fakeEngine{store: openStore(t)}, nil)
}
