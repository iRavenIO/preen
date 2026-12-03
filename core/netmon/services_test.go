package netmon

import "testing"

func TestServiceName(t *testing.T) {
	for _, c := range []struct {
		proto string
		port  uint16
		want  string
	}{
		{"tcp", 22, "SSH"}, {"tcp", 443, "HTTPS"}, {"udp", 443, "QUIC"}, {"udp", 53, "DNS"},
		{"udp", 123, "NTP"}, {"tcp", 5223, "Apple Push"}, {"udp", 3478, "FaceTime"}, {"udp", 3497, "FaceTime"},
		{"tcp", 993, "IMAPS"}, {"tcp", 65000, ""}, {"udp", 22, ""}, {"icmp", 22, ""}, {"tcp", 3498, ""},
	} {
		if got := ServiceName(c.proto, c.port); got != c.want {
			t.Errorf("%s/%d: %q, want %q", c.proto, c.port, got, c.want)
		}
	}
	if n := len(services); n < 20 || n > 32 {
		t.Errorf("table has %d entries", n)
	}
}
