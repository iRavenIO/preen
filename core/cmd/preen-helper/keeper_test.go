//go:build preentest

package main

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"testing"

	"github.com/iRavenIO/preen/core/root"
)

const keeperReport = "DNS configuration\n\nresolver #1\n  nameserver[0] : 10.0.0.2\n  if_index : 20 (utun3)\n"

func has(list []netip.Addr, s string) bool {
	for _, a := range list {
		if a == netip.MustParseAddr(s) {
			return true
		}
	}
	return false
}

// A failed or oversized scutil report leaves the resolvers of the last good
// read in force, through the real Keeper of the helper.
func TestScutilFailureKeepsThePreviousResolvers(t *testing.T) {
	answer := func(ctx context.Context, args []string) ([]byte, bool, error) {
		return []byte(keeperReport), false, nil
	}
	defer root.SetScutilForTest(func(ctx context.Context, args []string) ([]byte, bool, error) { return answer(ctx, args) })()
	k := newKeeper()
	k.Log = func(string) {}
	if !has(k.KeepAddrs(), "10.0.0.2") {
		t.Fatal("the VPN name server is not kept")
	}
	for name, f := range map[string]func(context.Context, []string) ([]byte, bool, error){
		"error": func(context.Context, []string) ([]byte, bool, error) { return nil, false, errors.New("boom") },
		"cut":   func(context.Context, []string) ([]byte, bool, error) { return []byte("x"), true, nil },
		"big": func(context.Context, []string) ([]byte, bool, error) {
			return make([]byte, 256<<10+1), false, nil
		},
	} {
		answer = f
		if got := k.KeepAddrs(); !has(got, "10.0.0.2") {
			t.Errorf("%s: the name server was dropped: %s", name, fmt.Sprint(got))
		}
	}
}
