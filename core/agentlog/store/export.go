package store

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"
)

// Format is how Export writes.
type Format string

// The formats.
const (
	FormatJSON Format = "json" // one action per line
	FormatText Format = "text" // one tab separated line per action
)

var flat = strings.NewReplacer("\n", " ", "\t", " ")

// Export writes the actions that pass the filter, oldest first, masked as they
// are stored.
func (s *Store) Export(ctx context.Context, w io.Writer, f Filter, format Format) error {
	if format != FormatJSON && format != FormatText {
		return fmt.Errorf("agent log: unknown format %q", format)
	}
	b := bufio.NewWriter(w)
	enc := json.NewEncoder(b)
	enc.SetEscapeHTML(false)
	err := s.each(ctx, f, func(a *Action, at int64) error {
		if format == FormatJSON {
			return enc.Encode(a)
		}
		cols := []string{time.Unix(0, at).UTC().Format(time.RFC3339), a.Agent, a.Session, a.Project,
			string(a.Kind), a.Tool, string(a.Result), a.Target, a.Detail}
		for i := range cols {
			cols[i] = flat.Replace(cols[i])
		}
		_, err := fmt.Fprintln(b, strings.Join(cols, "\t"))
		return err
	}, nil)
	if ferr := b.Flush(); err == nil {
		err = ferr
	}
	return err
}
