package netmon

import "encoding/binary"

const maxRecordLen = 1 << 14

// validHost says whether s is a host name Preen will show: dot separated
// labels of at most 63 letters, digits, hyphens or underscores, none empty,
// at most 253 bytes in all.
func validHost(s string) bool {
	if s == "" || len(s) > maxNameLen {
		return false
	}
	run := 0
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b == '.' {
			if run == 0 {
				return false
			}
			run = 0
			continue
		}
		if !hostChar(b) {
			return false
		}
		run++
		if run > maxLabelLen {
			return false
		}
	}
	return run > 0
}

func lowerString(s string) string {
	b := []byte(s)
	for i := range b {
		b[i] = lower(b[i])
	}
	return string(b)
}

// ParseClientHelloSNI reads a TCP payload that starts with a TLS record that
// holds a whole ClientHello and returns the first host_name of its
// server_name extension, in lower case. A hello that is longer than the
// payload (a large modern hello does not fit one segment) is read as far as it
// goes with the same checks, and gives a name only if the whole server_name
// extension lies inside the payload. A hello with no server name, or one that
// is malformed anywhere in the part present, gives false.
func ParseClientHelloSNI(payload []byte) (string, bool) {
	if len(payload) < 5 || payload[0] != 22 || payload[1] != 3 || payload[2] < 1 || payload[2] > 4 {
		return "", false
	}
	rl := int(binary.BigEndian.Uint16(payload[3:]))
	if rl > maxRecordLen {
		return "", false
	}
	cut := rl > len(payload)-5 // the record goes on past the payload
	if cut {
		rl = len(payload) - 5
	}
	rec := payload[5 : 5+rl]
	if len(rec) < 4 || rec[0] != 1 {
		return "", false
	}
	hl := int(rec[1])<<16 | int(rec[2])<<8 | int(rec[3])
	short := false // the hello goes on past what is present
	if hl > len(rec)-4 {
		if !cut {
			return "", false
		}
		short = true
		hl = len(rec) - 4
	}
	b := rec[4 : 4+hl]
	// version (2) and random (32)
	if len(b) < 34 {
		return "", false
	}
	b = b[34:]
	var ok bool
	// session id, cipher suites, compression methods
	if b, ok = skip8(b); !ok {
		return "", false
	}
	if b, ok = skip16(b); !ok {
		return "", false
	}
	if b, ok = skip8(b); !ok {
		return "", false
	}
	if len(b) < 2 {
		return "", false
	}
	el := int(binary.BigEndian.Uint16(b))
	if el > len(b)-2 {
		if !short {
			return "", false
		}
		el = len(b) - 2
	}
	exts := b[2 : 2+el]
	for len(exts) > 0 {
		if len(exts) < 4 {
			return "", false
		}
		typ := binary.BigEndian.Uint16(exts)
		l := int(binary.BigEndian.Uint16(exts[2:]))
		if l > len(exts)-4 {
			return "", false
		}
		data := exts[4 : 4+l]
		exts = exts[4+l:]
		if typ == 0 {
			return serverName(data)
		}
	}
	return "", false
}

func skip8(b []byte) ([]byte, bool) {
	if len(b) < 1 || int(b[0]) > len(b)-1 {
		return nil, false
	}
	return b[1+int(b[0]):], true
}

func skip16(b []byte) ([]byte, bool) {
	if len(b) < 2 {
		return nil, false
	}
	n := int(binary.BigEndian.Uint16(b))
	if n > len(b)-2 {
		return nil, false
	}
	return b[2+n:], true
}

// serverName reads the body of a server_name extension.
func serverName(d []byte) (string, bool) {
	if len(d) < 2 {
		return "", false
	}
	ll := int(binary.BigEndian.Uint16(d))
	if ll != len(d)-2 {
		return "", false
	}
	list := d[2:]
	for len(list) > 0 {
		if len(list) < 3 {
			return "", false
		}
		nt := list[0]
		nl := int(binary.BigEndian.Uint16(list[1:]))
		if nl > len(list)-3 {
			return "", false
		}
		name := list[3 : 3+nl]
		list = list[3+nl:]
		if nt != 0 {
			continue
		}
		s := string(name)
		if !validHost(s) {
			return "", false
		}
		return lowerString(s), true
	}
	return "", false
}
