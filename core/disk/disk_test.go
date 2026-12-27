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

func TestVolume(t *testing.T) {
	total, raw, withPurgeable, err := Volume(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if raw <= 0 || total < raw || withPurgeable < raw {
		t.Errorf("total = %d, raw = %d, withPurgeable = %d", total, raw, withPurgeable)
	}
	if _, _, _, err := Volume("/no/such/folder"); err == nil {
		t.Error("a folder that is not there has a volume")
	}
}
