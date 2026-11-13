package disk

import "testing"

func TestFree(t *testing.T) {
	raw, withPurgeable, err := Free(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if raw <= 0 || withPurgeable <= 0 {
		t.Errorf("raw = %d, withPurgeable = %d, want both positive", raw, withPurgeable)
	}
	if withPurgeable < raw {
		t.Errorf("withPurgeable = %d is below raw = %d", withPurgeable, raw)
	}
}
