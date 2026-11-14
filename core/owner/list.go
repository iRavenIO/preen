package owner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/paths"
)

// MaxRecords is the most records one list may return. A longer answer is an
// error, never a quiet cut, so nothing is hidden.
const MaxRecords = 10000

// Record is one thing a tool listed: the named fields as text, and the path
// that stands for it (empty when the list has no path field or it is empty).
type Record struct {
	Path   string
	Fields map[string]string
}

// run vets the tool's binary and runs one read-only command.
func run(ctx context.Context, t catalogue.Tool, args []string) (Output, error) {
	b, err := Resolve(t)
	if err != nil {
		return Output{}, err
	}
	env, err := Env(t)
	if err != nil {
		return Output{}, err
	}
	out, err := Run(ctx, b, args, env, t.Timeout, ListLimit)
	if err != nil {
		return out, fmt.Errorf("owner: %s: %w", t.ID, err)
	}
	switch {
	case out.TimedOut:
		return out, fmt.Errorf("owner: %s: timed out after %s", t.ID, t.Timeout)
	case out.Canceled:
		return out, fmt.Errorf("owner: %s: cancelled", t.ID)
	case out.Signaled:
		return out, fmt.Errorf("owner: %s: ended by a signal", t.ID)
	case out.Exit != 0:
		return out, fmt.Errorf("owner: %s: exit status %d", t.ID, out.Exit)
	case out.Incomplete:
		return out, fmt.Errorf("owner: %s: a process it started kept the output open", t.ID)
	case out.StdoutCut:
		return out, fmt.Errorf("owner: %s: output is longer than %d bytes", t.ID, ListLimit)
	}
	return out, nil
}

// Locate runs the tool's locate command and returns the folders it names.
func Locate(ctx context.Context, t catalogue.Tool) ([]string, error) {
	if t.Locate == nil {
		return nil, fmt.Errorf("owner: tool %q has no locate command", t.ID)
	}
	out, err := run(ctx, t, t.Locate.Args)
	if err != nil {
		return nil, err
	}
	dirs, err := parseLocate(t.Locate, out.Stdout)
	if err != nil {
		return nil, err
	}
	for _, d := range dirs {
		if err := checkLocated(d); err != nil {
			return nil, err
		}
	}
	return dirs, nil
}

// checkLocated refuses a located folder that is the root, the home, a folder
// that holds the home, or one the protected-path rules refuse.
func checkLocated(dir string) error {
	home, err := paths.Expand("~")
	if err != nil {
		return err
	}
	if dir == "/" {
		return errors.New("owner: the tool names / as its folder")
	}
	if r := paths.Relate(dir, home); r == paths.Equal || r == paths.Contains {
		return fmt.Errorf("owner: the tool names %s, which is the home folder or holds it", dir)
	}
	if v := paths.Check(dir); !v.Allowed {
		return fmt.Errorf("owner: the tool names %s, which is refused (%s %s)", dir, v.Reason, v.Protected)
	}
	return nil
}

// cleanAbs reports whether p is a clean absolute path other than /.
func cleanAbs(p string) bool {
	return path.IsAbs(p) && path.Clean(p) == p && p != "/" && !strings.ContainsRune(p, 0)
}

func parseLocate(l *catalogue.Locate, data []byte) ([]string, error) {
	var vals []string
	switch l.Parse {
	case catalogue.ParseLine:
		for _, line := range strings.Split(string(data), "\n") {
			if line = strings.TrimSpace(line); line != "" {
				vals = append(vals, line)
			}
		}
	case catalogue.ParseJSON:
		doc, err := decodeJSON(data)
		if err != nil {
			return nil, err
		}
		v, ok := getPath(doc, l.Field)
		if !ok {
			return nil, fmt.Errorf("owner: locate output has no field %q", l.Field)
		}
		switch x := v.(type) {
		case string:
			vals = []string{strings.TrimSpace(x)}
		case []any:
			for _, e := range x {
				s, isStr := e.(string)
				if !isStr {
					return nil, errors.New("owner: locate field holds a value that is not text")
				}
				vals = append(vals, strings.TrimSpace(s))
			}
		default:
			return nil, errors.New("owner: locate field is not text")
		}
	default:
		return nil, fmt.Errorf("owner: unknown locate parse %q", l.Parse)
	}
	if len(vals) == 0 {
		return nil, errors.New("owner: locate output holds no path")
	}
	for _, v := range vals {
		if !cleanAbs(v) {
			return nil, fmt.Errorf("owner: locate output %q is not a clean absolute path", v)
		}
	}
	return vals, nil
}

// List runs the tool's named list command and parses its output.
func List(ctx context.Context, t catalogue.Tool, name string) ([]Record, error) {
	var list *catalogue.ToolList
	for i := range t.Lists {
		if t.Lists[i].Name == name {
			list = &t.Lists[i]
		}
	}
	if list == nil {
		return nil, fmt.Errorf("owner: tool %q has no list %q", t.ID, name)
	}
	out, err := run(ctx, t, list.Args)
	if err != nil {
		return nil, err
	}
	return parseList(*list, out.Stdout)
}

func parseList(l catalogue.ToolList, data []byte) ([]Record, error) {
	switch l.Parse {
	case catalogue.ParseJSON:
		return parseListJSON(l, data)
	case catalogue.ParseTable:
		return parseListTable(l, data)
	}
	return nil, fmt.Errorf("owner: unknown list parse %q", l.Parse)
}

func decodeJSON(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("owner: output is not JSON: %v", err)
	}
	if _, err := dec.Token(); err == nil {
		return nil, errors.New("owner: output holds more than one JSON value")
	}
	return v, nil
}

// getPath follows a dotted path through nested objects. An empty path is the
// document itself.
func getPath(v any, p string) (any, bool) {
	if p == "" {
		return v, true
	}
	for _, k := range strings.Split(p, ".") {
		m, ok := v.(map[string]any)
		if !ok {
			return nil, false
		}
		if v, ok = m[k]; !ok {
			return nil, false
		}
	}
	return v, true
}

// text turns a JSON value into the text of a record field. A missing value
// and null are empty.
func text(v any, ok bool) string {
	if !ok {
		return ""
	}
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		if x {
			return "true"
		}
		return "false"
	case json.Number:
		return x.String()
	}
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

func parseListJSON(l catalogue.ToolList, data []byte) ([]Record, error) {
	doc, err := decodeJSON(data)
	if err != nil {
		return nil, err
	}
	root, ok := getPath(doc, l.Field)
	if !ok {
		return nil, fmt.Errorf("owner: list output has no field %q", l.Field)
	}
	var items []map[string]any
	add := func(v any) error {
		m, isObj := v.(map[string]any)
		if !isObj {
			return errors.New("owner: list output holds an item that is not an object")
		}
		items = append(items, m)
		return nil
	}
	switch x := root.(type) {
	case []any:
		for _, e := range x {
			if err := add(e); err != nil {
				return nil, err
			}
		}
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if arr, isArr := x[k].([]any); isArr {
				for _, e := range arr {
					if err := add(e); err != nil {
						return nil, err
					}
				}
				continue
			}
			if err := add(x[k]); err != nil {
				return nil, err
			}
		}
	default:
		return nil, errors.New("owner: list output is neither an array nor an object")
	}
	if len(items) > MaxRecords {
		return nil, fmt.Errorf("owner: list output holds more than %d items", MaxRecords)
	}
	recs := make([]Record, 0, len(items))
	for _, it := range items {
		r := Record{Fields: make(map[string]string, len(l.Fields))}
		for _, f := range l.Fields {
			v, ok := getPath(it, f)
			r.Fields[f] = text(v, ok)
		}
		if l.PathField != "" {
			pv, _ := getPath(it, l.PathField)
			ps, isStr := pv.(string)
			if !isStr || !cleanAbs(ps) {
				return nil, fmt.Errorf("owner: list record %d (%s): %s is not a clean absolute path in text", len(recs)+1, firstField(r, l), l.PathField)
			}
			r.Path = ps
		}
		recs = append(recs, r)
	}
	return recs, nil
}

func parseListTable(l catalogue.ToolList, data []byte) ([]Record, error) {
	if !utf8.Valid(data) {
		return nil, errors.New("owner: table output is not UTF-8")
	}
	doc := strings.ReplaceAll(string(data), "\r\n", "\n")
	lines := strings.Split(doc, "\n")
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) == 0 {
		return nil, errors.New("owner: table output is empty")
	}
	head := []rune(lines[0])
	if got := strings.Fields(lines[0]); strings.Join(got, " ") != strings.Join(l.Header, " ") {
		return nil, fmt.Errorf("owner: table header is %q, want %q", strings.Join(got, " "), strings.Join(l.Header, " "))
	}
	if len(l.Header) != len(l.Fields) {
		return nil, errors.New("owner: the list has a header and fields of different length")
	}
	// The column starts are where the header words begin.
	starts := make([]int, len(l.Header))
	pos := 0
	for i, w := range l.Header {
		wr := []rune(w)
		at := indexRunes(head, wr, pos)
		if at < 0 {
			return nil, fmt.Errorf("owner: header word %q not found", w)
		}
		starts[i] = at
		pos = at + len(wr)
	}
	var recs []Record
	for _, line := range lines[1:] {
		if strings.TrimSpace(line) == "" {
			continue
		}
		row := []rune(line)
		r := Record{Fields: make(map[string]string, len(l.Fields))}
		for i, f := range l.Fields {
			from := starts[i]
			to := len(row)
			if i+1 < len(starts) {
				to = starts[i+1]
			}
			if i > 0 && from < len(row) && row[from-1] != ' ' {
				return nil, fmt.Errorf("owner: table row %q does not line up with the header", line)
			}
			cell := ""
			if from < len(row) {
				if to > len(row) {
					to = len(row)
				}
				cell = strings.TrimSpace(string(row[from:to]))
			}
			r.Fields[f] = cell
		}
		if l.PathField != "" {
			if !cleanAbs(r.Fields[l.PathField]) {
				return nil, fmt.Errorf("owner: list record %d (%s): %s is not a clean absolute path", len(recs)+1, firstField(r, l), l.PathField)
			}
			r.Path = r.Fields[l.PathField]
		}
		recs = append(recs, r)
		if len(recs) > MaxRecords {
			return nil, fmt.Errorf("owner: table output holds more than %d rows", MaxRecords)
		}
	}
	return recs, nil
}

// indexRunes finds sub in s at or after from.
func indexRunes(s, sub []rune, from int) int {
	for i := from; i+len(sub) <= len(s); i++ {
		match := true
		for j := range sub {
			if s[i+j] != sub[j] {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

// firstField names a record for an error message.
func firstField(r Record, l catalogue.ToolList) string {
	if len(l.Fields) == 0 {
		return "?"
	}
	v := r.Fields[l.Fields[0]]
	if len(v) > 60 {
		v = v[:60]
	}
	return strconv.Quote(v)
}
