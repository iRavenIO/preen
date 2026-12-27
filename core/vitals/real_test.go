//go:build !preentest

package vitals

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestRealSanity(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	r := NewReader()
	ctx := context.Background()
	got, err := r.Read(ctx, Options{Home: home, Trash: true})
	if err != nil {
		t.Fatal(err)
	}
	if got.Memory.Installed == 0 || got.Disk.Total < got.Disk.Free || got.Disk.Free < 0 || got.CPU.UptimeSeconds <= 0 {
		t.Fatalf("not sane: %+v", got)
	}
	if got.Trash == nil || got.Trash.State == "" {
		t.Fatalf("trash: %+v", got.Trash)
	}
	// A percentage needs two good readings of the CPU; on a loaded Mac one can
	// fail, so the second reading gets a few tries.
	for try := 0; try < 5; try++ {
		time.Sleep(200 * time.Millisecond)
		got, err = r.Read(ctx, Options{Home: home})
		if err != nil {
			t.Fatal(err)
		}
		if got.CPU.Percent != nil {
			break
		}
	}
	if got.CPU.Percent == nil || *got.CPU.Percent < 0 || *got.CPU.Percent > 100 || got.Network.InBPS == nil {
		t.Fatalf("second reading: %+v", got)
	}
	t.Logf("%+v battery=%+v", got.Memory, got.Battery)
}

func BenchmarkRead(b *testing.B) {
	home, _ := os.UserHomeDir()
	r := NewReader()
	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := r.Read(ctx, Options{Home: home}); err != nil {
			b.Fatal(err)
		}
	}
}

func TestRealInterfacesStillRead(t *testing.T) {
	got, err := realSys().Net()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range got {
		if c.Name == "" {
			t.Fatalf("unnamed interface: %+v", c)
		}
	}
}
