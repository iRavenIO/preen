package rules

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/datafile"
	"github.com/iRavenIO/preen/core/speedtest"
)

func FuzzYARA(f *testing.F) {
	for _, s := range []string{
		`rule a { meta: description = "d" strings: $a = "abc" nocase wide $b = { 41 ?? [1-2] ( 42 | 43 ) } $c = /a+b/i condition: $a and #b > 1 or $c at 0 }`,
		`private rule m { condition: uint32(0) == 0xfeedface } rule b { strings: $x = "q" xor(1-3) base64 condition: m and for any of ($x*) : ( $ at 0 ) and for all i in (1..3) : ( uint8(i) == 1 ) }`,
		`import "hash" rule c { condition: hash.sha256(0, filesize) == "00" and filesize < 5KB }`,
		"rule x { condition: ( }\nrule y { condition: true }",
	} {
		f.Add([]byte(s))
	}
	facts := Facts{Size: 64, Head: []byte("abc\x00\x00ABCabcxyz\xfe\xed\xfa\xce 0123456789 aaaaabbbbbcccccdddddeeeeefffff...")}
	f.Fuzz(func(t *testing.T, src []byte) {
		if len(src) > 1<<16 {
			return
		}
		set, _, err := parseYARA(src, "fuzz")
		if err != nil || set == nil {
			return
		}
		set.SetBudget(200 * time.Millisecond)
		set.MatchFile(facts)
	})
}

func FuzzPlist(f *testing.F) {
	f.Add(plistDoc("<array>" + xent("OSX.Fx", leaf("public.unix-executable", pat("41424344"))) + "</array>"))
	f.Add(plistDoc(`<dict><key>ExtensionBlacklist</key><dict><key>Extensions</key><array><dict><key>CFBundleIdentifier</key><string>a</string><key>Developer Identifier</key><string>b</string></dict></array></dict></dict>`))
	f.Add([]byte("bplist00"))
	f.Add(plistDoc("<array><dict><key>a</key><data>AAAA</data><key>b</key><integer>0x10</integer></dict></array>"))
	facts := Facts{Size: 8, Head: []byte("#!ABCD.."), Path: "/tmp/x"}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<16 {
			return
		}
		if set, _, err := FromXProtectPlist(data); err == nil {
			set.MatchFile(facts)
		}
		if set, _, err := FromXProtectMeta(data); err == nil {
			set.MatchName("a", "b")
		}
	})
}

// FuzzMatchFile feeds hostile file bytes through a rule set: the rules of
// testdata, and Apple's XProtect files read in place when this Mac has them.
// It must not panic or run past a few seconds, whatever the bytes and size.
func FuzzMatchFile(f *testing.F) {
	src, err := os.ReadFile(filepath.Join("testdata", "rules.yar"))
	if err != nil {
		f.Fatal(err)
	}
	local, _, err := FromYARA(src, "testdata")
	if err != nil {
		f.Fatal(err)
	}
	sets := []*Set{local}
	if real, _, err := LoadXProtect(XProtectDir); err == nil && real != nil && (len(real.yr) > 0 || len(real.xp) > 0) {
		sets = append(sets, real)
	}
	for _, s := range sets {
		s.SetBudget(time.Second)
	}
	f.Add([]byte("\xcf\xfa\xed\xfe needle N\x00E\x00 xxxx aabb aa HAB ab ab99 xqqy"), int64(0))
	f.Add([]byte("#!/bin/sh\n"), int64(1<<30))
	f.Add([]byte{}, int64(-5))
	f.Add(append([]byte("\xfe\xed\xfa\xce"), make([]byte, 5000)...), int64(5004))
	f.Fuzz(func(t *testing.T, head []byte, size int64) {
		for _, s := range sets {
			start := time.Now()
			s.MatchFileResult(Facts{Size: size, Head: head, Path: "/tmp/x"})
			if d := time.Since(start); speedtest.Over(d, 5*time.Second) {
				speedtest.Slow(t, "took %v", d)
			}
		}
	})
}

// FuzzPreenRules feeds a hostile data file entry and hostile file bytes
// through the reader and the matcher of Preen's own rules.
func FuzzPreenRules(f *testing.F) {
	for _, s := range []string{
		`{"id":"a","family":"F","severity":"suspicious","desc":"D.","source":"s","type":"script","patterns":[{"text":"abcd","nocase":true},{"hex":"61626364"}]}`,
		`{"id":"a","family":"F","severity":"malware","desc":"D.","type":"plist","patterns":[{"at":1}],"new":{}}`,
		`{"id":"a","patterns":null,"type":7,"max_size":1e99}`,
		`[`,
	} {
		f.Add([]byte(s), []byte("#!/bin/sh\nABCD abcd"))
	}
	f.Fuzz(func(t *testing.T, raw, head []byte) {
		me, err := datafile.DecodeMalware([]json.RawMessage{raw})
		if err != nil {
			return
		}
		var es []PreenEntry
		for _, e := range me {
			p := PreenEntry{ID: e.ID, Family: e.Family, Severity: e.Severity, Hash: e.Hash, Team: e.Team, CDHash: e.CDHash,
				Name: e.Name, Path: e.Path, Bytes: e.Bytes, Type: e.Type, MaxSize: e.MaxSize}
			for _, x := range e.Patterns {
				p.Patterns = append(p.Patterns, PreenPattern(x))
			}
			es = append(es, p)
		}
		// What the reader takes, the matcher takes too.
		s, err := FromPreen(es)
		if err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		s.MatchFile(Facts{Head: head, Path: "/tmp/x"})
	})
}
