package catalogue

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// toolsFile holds the tool records. Like modules.yaml it sits next to the
// entry files and is not an entries file. It may be absent.
const toolsFile = "tools.yaml"

// Parse formats of a locate or list command.
const (
	ParseLine  = "line"  // one value per line
	ParseJSON  = "json"  // JSON, read from Field
	ParseTable = "table" // a strict text table with a fixed header
)

var (
	envKeyRE   = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)
	fieldPathE = regexp.MustCompile(`^[A-Za-z0-9_]+(\.[A-Za-z0-9_]+)*$`)
	maxTimeout = time.Hour
)

// reservedEnv are the keys the engine always sets itself.
var reservedEnv = map[string]bool{"HOME": true, "USER": true, "LOGNAME": true, "TMPDIR": true, "PATH": true, "LANG": true}

// Tool is a program that owns data and can list or remove it. Nothing here
// runs anything; the owner package vets the binary and runs the commands.
type Tool struct {
	ID       string
	Binaries []string // absolute paths, tried in order; PATH is never used
	Env      map[string]string
	Locate   *Locate
	Lists    []ToolList
	Timeout  time.Duration
}

// Locate is the read-only command that says where the tool keeps its data.
type Locate struct {
	Args  []string
	Parse string // ParseLine or ParseJSON
	Field string // JSON only: dotted path of the value
}

// ToolList is a named read-only command that lists what the tool can remove.
type ToolList struct {
	Name      string
	Args      []string
	Parse     string   // ParseJSON or ParseTable
	Field     string   // JSON only: dotted path to the array, or to an object whose values are the items; empty for the document itself
	Header    []string // table only: the exact header words
	Fields    []string // the names an item can be asked for
	PathField string   // the field that holds the item's path, when it has one
}

func (l ToolList) hasField(f string) bool {
	for _, x := range l.Fields {
		if x == f {
			return true
		}
	}
	return false
}

func (t Tool) clone() Tool {
	t.Binaries = append([]string(nil), t.Binaries...)
	if t.Env != nil {
		env := make(map[string]string, len(t.Env))
		for k, v := range t.Env {
			env[k] = v
		}
		t.Env = env
	}
	if t.Locate != nil {
		l := *t.Locate
		l.Args = append([]string(nil), l.Args...)
		t.Locate = &l
	}
	lists := make([]ToolList, len(t.Lists))
	for i, l := range t.Lists {
		l.Args = append([]string(nil), l.Args...)
		l.Header = append([]string(nil), l.Header...)
		l.Fields = append([]string(nil), l.Fields...)
		lists[i] = l
	}
	t.Lists = lists
	return t
}

type rawTool struct {
	ID       string            `yaml:"id"`
	Binaries []string          `yaml:"binaries"`
	Env      map[string]string `yaml:"env"`
	Locate   *struct {
		Args  []string `yaml:"args"`
		Parse string   `yaml:"parse"`
		Field string   `yaml:"field"`
	} `yaml:"locate"`
	Lists []struct {
		Name      string   `yaml:"name"`
		Args      []string `yaml:"args"`
		Parse     string   `yaml:"parse"`
		Field     string   `yaml:"field"`
		Header    []string `yaml:"header"`
		Fields    []string `yaml:"fields"`
		PathField string   `yaml:"path_field"`
	} `yaml:"lists"`
	Timeout string `yaml:"timeout"`
}

type rawTools struct {
	Tools []rawTool `yaml:"tools"`
}

// loadTools reads and checks tools.yaml. A missing file means no tools.
func loadTools(fsys fs.FS) ([]Tool, error) {
	data, err := fs.ReadFile(fsys, toolsFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %v", ErrDecode, toolsFile, err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var raw rawTools
	if err := dec.Decode(&raw); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: %s: %v", ErrDecode, toolsFile, err)
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: %s: more than one YAML document", ErrDecode, toolsFile)
	}
	var tools []Tool
	seen := map[string]bool{}
	for _, r := range raw.Tools {
		t, err := buildTool(r)
		if err != nil {
			return nil, err
		}
		if seen[t.ID] {
			return nil, fmt.Errorf("%w: %s: tool %q is described twice", ErrTool, toolsFile, t.ID)
		}
		seen[t.ID] = true
		tools = append(tools, t)
	}
	return tools, nil
}

func buildTool(r rawTool) (Tool, error) {
	bad := func(format string, args ...any) error {
		return fmt.Errorf("%w: %s: tool %q: %s", ErrTool, toolsFile, r.ID, fmt.Sprintf(format, args...))
	}
	if !idRE.MatchString(r.ID) {
		return Tool{}, bad("id must match [a-z0-9.-]+")
	}
	t := Tool{ID: r.ID}
	if len(r.Binaries) == 0 {
		return Tool{}, bad("binaries is empty")
	}
	for _, b := range r.Binaries {
		if !strings.HasPrefix(b, "/") || b == "/" || path.Clean(b) != b || strings.ContainsRune(b, 0) {
			return Tool{}, bad("binary %q must be a clean absolute path", b)
		}
		t.Binaries = append(t.Binaries, b)
	}
	if len(r.Env) > 0 {
		t.Env = map[string]string{}
	}
	for k, v := range r.Env {
		switch {
		case !envKeyRE.MatchString(k):
			return Tool{}, bad("env key %q must be upper case letters, digits and _", k)
		case reservedEnv[k]:
			return Tool{}, bad("env key %q is set by the engine itself", k)
		case strings.HasPrefix(k, "DYLD_") || strings.HasPrefix(k, "LD_"):
			return Tool{}, bad("env key %q changes how programs are loaded", k)
		case strings.ContainsRune(v, 0):
			return Tool{}, bad("env %s holds a NUL", k)
		}
		t.Env[k] = v
	}
	if r.Locate != nil {
		l := r.Locate
		if err := checkArgs(l.Args); err != nil {
			return Tool{}, bad("locate: %v", err)
		}
		if err := checkParse(l.Parse, l.Field, nil, nil, ParseLine, ParseJSON); err != nil {
			return Tool{}, bad("locate: %v", err)
		}
		t.Locate = &Locate{Args: append([]string(nil), l.Args...), Parse: l.Parse, Field: l.Field}
	}
	names := map[string]bool{}
	for _, l := range r.Lists {
		if !idRE.MatchString(l.Name) {
			return Tool{}, bad("list name %q must match [a-z0-9.-]+", l.Name)
		}
		if names[l.Name] {
			return Tool{}, bad("list %q is described twice", l.Name)
		}
		names[l.Name] = true
		if err := checkArgs(l.Args); err != nil {
			return Tool{}, bad("list %q: %v", l.Name, err)
		}
		if err := checkParse(l.Parse, l.Field, l.Header, l.Fields, ParseJSON, ParseTable); err != nil {
			return Tool{}, bad("list %q: %v", l.Name, err)
		}
		if l.PathField != "" {
			ok := false
			for _, f := range l.Fields {
				ok = ok || f == l.PathField
			}
			if !ok {
				return Tool{}, bad("list %q: path_field %q is not in fields", l.Name, l.PathField)
			}
		}
		t.Lists = append(t.Lists, ToolList{Name: l.Name, Args: append([]string(nil), l.Args...), Parse: l.Parse,
			Field: l.Field, Header: append([]string(nil), l.Header...), Fields: append([]string(nil), l.Fields...), PathField: l.PathField})
	}
	d, err := time.ParseDuration(r.Timeout)
	switch {
	case r.Timeout == "" || err != nil:
		return Tool{}, bad("timeout %q is not a duration such as 10m", r.Timeout)
	case d <= 0 || d > maxTimeout:
		return Tool{}, bad("timeout %s must be above 0 and at most %s", d, maxTimeout)
	}
	t.Timeout = d
	return t, nil
}

// checkArgs refuses an empty argument list and any placeholder: read-only
// commands of a tool take fixed arguments only.
func checkArgs(args []string) error {
	if len(args) == 0 {
		return errors.New("args is empty")
	}
	for _, a := range args {
		if a == "" || strings.ContainsRune(a, 0) || strings.ContainsAny(a, "{}") {
			return fmt.Errorf("argument %q must be fixed text", a)
		}
	}
	return nil
}

// checkParse checks the parse description of a locate (allowed formats line
// and json) or a list (json and table).
func checkParse(parse, field string, header, fields []string, allowed ...string) error {
	ok := false
	for _, a := range allowed {
		ok = ok || parse == a
	}
	if !ok {
		return fmt.Errorf("parse %q must be one of %s", parse, strings.Join(allowed, ", "))
	}
	if field != "" && !fieldPathE.MatchString(field) {
		return fmt.Errorf("field %q is not a dotted field path", field)
	}
	isList := len(allowed) > 0 && allowed[len(allowed)-1] == ParseTable
	switch parse {
	case ParseLine:
		if field != "" {
			return errors.New("parse line takes no field")
		}
	case ParseJSON:
		if !isList && field == "" {
			return errors.New("parse json needs a field")
		}
		if len(header) > 0 {
			return errors.New("parse json takes no header")
		}
	case ParseTable:
		if field != "" {
			return errors.New("parse table takes no field")
		}
		if len(header) == 0 || len(header) != len(fields) {
			return errors.New("parse table needs a header with one word per field")
		}
		for _, h := range header {
			if strings.TrimSpace(h) == "" || strings.ContainsAny(h, " \t\x00") {
				return fmt.Errorf("header word %q must be one word", h)
			}
		}
	}
	if isList {
		if len(fields) == 0 {
			return errors.New("fields is empty")
		}
		seen := map[string]bool{}
		for _, f := range fields {
			if !fieldPathE.MatchString(f) || seen[f] {
				return fmt.Errorf("field name %q is invalid or repeated", f)
			}
			seen[f] = true
		}
	} else if len(fields) > 0 || len(header) > 0 {
		return errors.New("a locate takes no fields or header")
	}
	return nil
}

// Tools returns copies of the tool records, in file order.
func (c *Catalogue) Tools() []Tool {
	out := make([]Tool, len(c.tools))
	for i, t := range c.tools {
		out[i] = t.clone()
	}
	return out
}

// Tool returns a copy of the tool with the given id.
func (c *Catalogue) Tool(id string) (Tool, bool) {
	for _, t := range c.tools {
		if t.ID == id {
			return t.clone(), true
		}
	}
	return Tool{}, false
}
