package nethist

import (
	"errors"
	"strings"
	"testing"
)

func fp(v float64) *float64 { return &v }

// goodReq is a valid request of app at time at.
func goodReq(seq uint64, at int64, app string) Request {
	return Request{
		Seq: seq, At: at, AppKey: app, App: "App " + app, BundleID: "com.example." + app,
		Path: "/Applications/" + app + ".app", Host: "example.com", IP: "93.184.216.34", Port: 443,
		Proto: "TCP", Direction: "outgoing", Country: "US", CountryName: "United States", Place: "Boston",
		Lon: fp(-71.06), Lat: fp(42.36), BytesIn: 100, BytesOut: 10,
	}
}

func TestRequestValid(t *testing.T) {
	if err := goodReq(1, 1000, "a").Valid(); err != nil {
		t.Fatalf("good request refused: %v", err)
	}
	min := Request{At: 1, AppKey: "k", App: "n", IP: "2606:4700::1", Port: 1, Proto: "UDP", Direction: "incoming"}
	if err := min.Valid(); err != nil {
		t.Fatalf("minimal request refused: %v", err)
	}
	for _, ip := range []string{"100.63.255.255", "100.128.0.1"} {
		r := goodReq(1, 1000, "a")
		r.IP = ip
		if err := r.Valid(); err != nil {
			t.Fatalf("%s next to a refused range was refused: %v", ip, err)
		}
	}
	long := strings.Repeat("a", 256)
	cases := []struct {
		name string
		edit func(*Request)
	}{
		{"empty app key", func(r *Request) { r.AppKey = "" }},
		{"empty name", func(r *Request) { r.App = "" }},
		{"long key", func(r *Request) { r.AppKey = long }},
		{"long name", func(r *Request) { r.App = long }},
		{"long bundle id", func(r *Request) { r.BundleID = long }},
		{"long host", func(r *Request) { r.Host = long }},
		{"long place", func(r *Request) { r.Place = long }},
		{"long country name", func(r *Request) { r.CountryName = long }},
		{"long path", func(r *Request) { r.Path = "/" + strings.Repeat("a", 1024) }},
		{"control in name", func(r *Request) { r.App = "a\nb" }},
		{"control in host", func(r *Request) { r.Host = "a\x00b" }},
		{"control in path", func(r *Request) { r.Path = "/a\tb" }},
		{"C1 control in place", func(r *Request) { r.Place = "a\u0085b" }},
		{"bad UTF-8", func(r *Request) { r.Host = "a\xffb" }},
		{"empty ip", func(r *Request) { r.IP = "" }},
		{"not an ip", func(r *Request) { r.IP = "example.com" }},
		{"ip with zone", func(r *Request) { r.IP = "2606:4700::1%en0" }},
		{"mapped ip", func(r *Request) { r.IP = "::ffff:93.184.216.34" }},
		{"ip not canonical", func(r *Request) { r.IP = "2606:4700:0::1" }},
		{"loopback", func(r *Request) { r.IP = "127.0.0.1" }},
		{"loopback v6", func(r *Request) { r.IP = "::1" }},
		{"private", func(r *Request) { r.IP = "192.168.1.1" }},
		{"private 10", func(r *Request) { r.IP = "10.0.0.1" }},
		{"private v6", func(r *Request) { r.IP = "fd00::1" }},
		{"unique local fc00", func(r *Request) { r.IP = "fc00::1" }},
		{"carrier-grade NAT", func(r *Request) { r.IP = "100.64.0.1" }},
		{"carrier-grade NAT end", func(r *Request) { r.IP = "100.127.255.254" }},
		{"reserved", func(r *Request) { r.IP = "240.0.0.1" }},
		{"reserved end", func(r *Request) { r.IP = "254.255.255.255" }},
		{"broadcast", func(r *Request) { r.IP = "255.255.255.255" }},
		{"link-local", func(r *Request) { r.IP = "169.254.1.1" }},
		{"link-local v6", func(r *Request) { r.IP = "fe80::1" }},
		{"unspecified", func(r *Request) { r.IP = "0.0.0.0" }},
		{"unspecified v6", func(r *Request) { r.IP = "::" }},
		{"multicast", func(r *Request) { r.IP = "224.0.0.251" }},
		{"multicast v6", func(r *Request) { r.IP = "ff02::fb" }},
		{"port 0", func(r *Request) { r.Port = 0 }},
		{"proto", func(r *Request) { r.Proto = "tcp" }},
		{"proto other", func(r *Request) { r.Proto = "ICMP" }},
		{"direction", func(r *Request) { r.Direction = "both" }},
		{"country lower", func(r *Request) { r.Country = "us" }},
		{"country long", func(r *Request) { r.Country = "USA" }},
		{"country one", func(r *Request) { r.Country = "U" }},
		{"lon only", func(r *Request) { r.Lat = nil }},
		{"lat only", func(r *Request) { r.Lon = nil }},
		{"lon high", func(r *Request) { r.Lon = fp(180.5) }},
		{"lon low", func(r *Request) { r.Lon = fp(-181) }},
		{"lat high", func(r *Request) { r.Lat = fp(90.1) }},
		{"lat low", func(r *Request) { r.Lat = fp(-91) }},
		{"at zero", func(r *Request) { r.At = 0 }},
		{"at negative", func(r *Request) { r.At = -5 }},
		{"ended before at", func(r *Request) { r.Ended = r.At - 1 }},
		{"ended negative", func(r *Request) { r.Ended = -1 }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := goodReq(1, 1000, "a")
			c.edit(&r)
			if err := r.Valid(); !errors.Is(err, ErrInvalid) {
				t.Fatalf("Valid() = %v, want ErrInvalid", err)
			}
		})
	}
	r := goodReq(1, 1000, "a")
	r.Ended = 1000
	if err := r.Valid(); err != nil {
		t.Fatalf("ended at its start refused: %v", err)
	}
}
