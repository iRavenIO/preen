package plistx

import (
	"testing"
	"unicode/utf16"
)

func TestDoubledKey(t *testing.T) {
	w := &bw{}
	k, a, b := w.str("k"), w.str("first"), w.str("second")
	for name, c := range map[string]struct {
		data []byte
		want string
	}{
		"binary": {w.build(w.dict([]int{k, k}, []int{a, b})), "first"},
		"xml":    {[]byte(`<plist><dict><key>k</key><string>first</string><key>k</key><string>second</string></dict></plist>`), "second"},
	} {
		v, err := Parse(c.data)
		if err != nil || v.(map[string]any)["k"] != c.want {
			t.Errorf("%s: %v %v, want %q", name, v, err, c.want)
		}
	}
}

func TestXMLIntegers(t *testing.T) {
	for in, want := range map[string]any{
		"010": int64(10), "08": int64(8), "-7": int64(-7), "0x1F": int64(31), "-0x10": int64(-16),
		"18446744073709551615": uint64(1<<64 - 1),
	} {
		v, err := Parse([]byte("<plist><integer>" + in + "</integer></plist>"))
		if err != nil || v != want {
			t.Errorf("%s: %v %v, want %v", in, v, err, want)
		}
	}
	for _, in := range []string{"0b1", "0o7", "1_000", "0x", "0x-1"} {
		mustFail(t, in, []byte("<plist><integer>"+in+"</integer></plist>"))
	}
}

// A chain of arrays, each read near the top before the next one wraps it, is
// still too deep.
func TestSharedObjectsCannotPassMaxDepth(t *testing.T) {
	w := &bw{}
	chain := []int{w.arr()}
	for range MaxDepth + 5 {
		chain = append(chain, w.arr(chain[len(chain)-1]))
	}
	mustFail(t, "deep through shared objects", w.build(w.arr(chain...)))
}

func TestOtherCharacterSets(t *testing.T) {
	text := `<?xml version="1.0" encoding="UTF-16"?><plist><string>é</string></plist>`
	wide := []byte{0xFF, 0xFE}
	for _, u := range utf16.Encode([]rune(text)) {
		wide = append(wide, byte(u), byte(u>>8))
	}
	latin := []byte("<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?><plist><string>\xe9</string></plist>")
	for name, data := range map[string][]byte{"utf-16": wide, "iso-8859-1": latin} {
		if v, err := Parse(data); err != nil || v != "é" {
			t.Errorf("%s: %q %v", name, v, err)
		}
	}
}
