// Package dataindex reads and writes index.json, the list of the newer data
// files on the server. It has no network in it and trusts nothing: a file the
// index names is still checked by core/datafile before it is used.
package dataindex

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"

	"github.com/iRavenIO/preen/core/datafile"
)

const (
	// Format is the form of index.json this package reads and writes.
	Format = 1
	// MaxBytes is the largest index that is read.
	MaxBytes = 64 << 10
	// MaxFile is the largest data file an index may name, the limit of a read
	// in core/datafile.
	MaxFile = 257 << 20
)

// Entry is one kind's newest file.
type Entry struct {
	Kind    string `json:"kind"`
	Version int64  `json:"version"`
	File    string `json:"file"`
	Size    int64  `json:"size"`
}

// Index is index.json.
type Index struct {
	Format int     `json:"format"`
	Kinds  []Entry `json:"kinds"`
}

var nameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// PlainName says whether s is a file name with no path in it.
func PlainName(s string) bool { return nameRE.MatchString(s) }

// Parse reads an index strictly. A kind and a field this Preen does not know
// are left out; every other fault refuses the whole index.
func Parse(raw []byte) (Index, error) {
	var out Index
	if len(raw) > MaxBytes {
		return out, errors.New("dataindex: the index is larger than 64 KiB")
	}
	if err := noDuplicateKeys(raw); err != nil {
		return out, err
	}
	top, err := object(raw, "format", "kinds")
	if err != nil {
		return out, err
	}
	if err := json.Unmarshal(top["format"], &out.Format); err != nil || out.Format != Format {
		return Index{}, errors.New("dataindex: the format is not 1")
	}
	var list []json.RawMessage
	if err := json.Unmarshal(top["kinds"], &list); err != nil || list == nil {
		return Index{}, errors.New("dataindex: kinds is not a list")
	}
	known := datafile.Kinds()
	seen := map[string]bool{}
	out.Kinds = []Entry{}
	for _, item := range list {
		f, err := object(item, "kind", "version", "file", "size")
		if err != nil {
			return Index{}, err
		}
		var kind string
		if err := json.Unmarshal(f["kind"], &kind); err != nil || kind == "" {
			return Index{}, errors.New("dataindex: an entry has no kind")
		}
		if seen[kind] {
			return Index{}, fmt.Errorf("dataindex: the kind %q is named twice", kind)
		}
		seen[kind] = true
		if !slices.Contains(known, kind) {
			continue
		}
		e := Entry{Kind: kind}
		if err := json.Unmarshal(f["version"], &e.Version); err != nil || e.Version < 1 {
			return Index{}, fmt.Errorf("dataindex: %s: the version is not a number of 1 or more", kind)
		}
		if err := json.Unmarshal(f["file"], &e.File); err != nil || !PlainName(e.File) {
			return Index{}, fmt.Errorf("dataindex: %s: the file is not a plain file name", kind)
		}
		if err := json.Unmarshal(f["size"], &e.Size); err != nil || e.Size < 1 || e.Size > MaxFile {
			return Index{}, fmt.Errorf("dataindex: %s: the size is out of range", kind)
		}
		out.Kinds = append(out.Kinds, e)
	}
	return out, nil
}

// object reads raw as an object that holds the named keys, spelt as named.
// encoding/json alone would also take another case of a key.
func object(raw []byte, keys ...string) (map[string]json.RawMessage, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return nil, errors.New("dataindex: not a JSON object")
	}
	for _, k := range keys {
		if _, ok := m[k]; !ok {
			return nil, fmt.Errorf("dataindex: the field %q is missing", k)
		}
	}
	return m, nil
}

// noDuplicateKeys refuses text that is not one JSON value, or that has a key
// twice in one object.
func noDuplicateKeys(raw []byte) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	bad := errors.New("dataindex: not valid JSON")
	var value func(depth int) error
	value = func(depth int) error {
		t, err := dec.Token()
		if err != nil || depth > 8 {
			return bad
		}
		d, ok := t.(json.Delim)
		if !ok {
			return nil
		}
		keys := map[string]bool{}
		for dec.More() {
			if d == '{' {
				k, err := dec.Token()
				name, isName := k.(string)
				if err != nil || !isName {
					return bad
				}
				if keys[name] {
					return fmt.Errorf("dataindex: the key %q is there twice", name)
				}
				keys[name] = true
			}
			if err := value(depth + 1); err != nil {
				return err
			}
		}
		if _, err := dec.Token(); err != nil {
			return bad
		}
		return nil
	}
	if err := value(0); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return bad
	}
	return nil
}

// Newer gives the entries whose version is higher than the installed one. A
// kind that is not in installed has no data yet and is newer.
func Newer(ix Index, installed map[string]int64) []Entry {
	var out []Entry
	for _, e := range ix.Kinds {
		if e.Version > installed[e.Kind] {
			out = append(out, e)
		}
	}
	return out
}

// Encode writes an index and reads it back, so that nothing is written that a
// reader would refuse.
func Encode(ix Index) ([]byte, error) {
	b, err := json.MarshalIndent(ix, "", "  ")
	if err != nil {
		return nil, err
	}
	b = append(b, '\n')
	back, err := Parse(b)
	if err != nil {
		return nil, err
	}
	if len(back.Kinds) != len(ix.Kinds) {
		return nil, errors.New("dataindex: the index names a kind this build does not know")
	}
	return b, nil
}
