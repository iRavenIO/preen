package dataindex

import (
	"strings"
	"testing"
)

const good = `{"format":1,"kinds":[{"kind":"malware","version":5,"file":"malware-5.pdat","size":10},{"kind":"geoip","version":3,"file":"geoip-3.pdat","size":9}]}`

func TestParseRefusals(t *testing.T) {
	one := func(entry string) string { return `{"format":1,"kinds":[` + entry + `]}` }
	cases := map[string]string{
		"too large":        good + strings.Repeat(" ", MaxBytes),
		"not JSON":         `{`,
		"trailing value":   good + `{}`,
		"format 2":         `{"format":2,"kinds":[]}`,
		"no format":        `{"kinds":[]}`,
		"kinds null":       `{"format":1,"kinds":null}`,
		"format text":      `{"format":"1","kinds":[]}`,
		"other case":       one(`{"Kind":"malware","version":1,"file":"a","size":1}`),
		"duplicate key":    `{"format":1,"format":1,"kinds":[]}`,
		"duplicate nested": one(`{"kind":"malware","version":1,"version":2,"file":"a","size":1}`),
		"kind twice":       one(`{"kind":"malware","version":1,"file":"a","size":1},{"kind":"malware","version":2,"file":"b","size":1}`),
		"version 0":        one(`{"kind":"malware","version":0,"file":"a","size":1}`),
		"version text":     one(`{"kind":"malware","version":"2","file":"a","size":1}`),
		"path":             one(`{"kind":"malware","version":1,"file":"../a","size":1}`),
		"sub folder":       one(`{"kind":"malware","version":1,"file":"a/b","size":1}`),
		"address":          one(`{"kind":"malware","version":1,"file":"https://x/a","size":1}`),
		"hidden name":      one(`{"kind":"malware","version":1,"file":".a","size":1}`),
		"size 0":           one(`{"kind":"malware","version":1,"file":"a","size":0}`),
		"size too big":     one(`{"kind":"malware","version":1,"file":"a","size":269484033}`),
	}
	for name, raw := range cases {
		if _, err := Parse([]byte(raw)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestUnknownKindIsLeftOut(t *testing.T) {
	ix, err := Parse([]byte(`{"format":1,"kinds":[{"kind":"later","version":0,"file":"x","size":1},{"kind":"malware","version":2,"file":"a","size":1}]}`))
	if err != nil || len(ix.Kinds) != 1 || ix.Kinds[0].Kind != "malware" {
		t.Fatalf("got %+v, %v", ix, err)
	}
}

// A later server may say more. What it adds changes nothing that is read, and
// does not open the door for what is refused.
func TestUnknownFieldIsLeftOut(t *testing.T) {
	ix, err := Parse([]byte(`{"format":1,"url":"https://x","kinds":[{"kind":"malware","version":2,"file":"a","size":1,"path":"../b","Version":9}]}`))
	want := Entry{Kind: "malware", Version: 2, File: "a", Size: 1}
	if err != nil || len(ix.Kinds) != 1 || ix.Kinds[0] != want {
		t.Fatalf("got %+v, %v", ix, err)
	}
	for name, raw := range map[string]string{
		"unknown key twice":          `{"format":1,"kinds":[],"a":1,"a":2}`,
		"unknown key twice in entry": `{"format":1,"kinds":[{"kind":"malware","version":1,"file":"a","size":1,"a":{"b":1,"b":2}}]}`,
		"unknown beside a path":      `{"format":1,"kinds":[{"kind":"malware","version":1,"file":"../a","size":1,"a":1}]}`,
		"unknown beside format 2":    `{"format":2,"kinds":[],"a":1}`,
		"unknown too large":          `{"format":1,"kinds":[],"a":"` + strings.Repeat("x", MaxBytes) + `"}`,
	} {
		if _, err := Parse([]byte(raw)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestNewer(t *testing.T) {
	ix, err := Parse([]byte(good))
	if err != nil {
		t.Fatal(err)
	}
	got := Newer(ix, map[string]int64{"malware": 5})
	if len(got) != 1 || got[0].Kind != "geoip" {
		t.Fatalf("equal version or missing kind wrong: %+v", got)
	}
	if got := Newer(ix, map[string]int64{"malware": 6, "geoip": 4}); len(got) != 0 {
		t.Fatalf("an older version is offered: %+v", got)
	}
}
