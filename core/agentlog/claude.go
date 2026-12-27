package agentlog

import (
	"context"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/fsx"
)

const (
	claudeName   = "Claude Code"
	claudePrefix = "claude-code"
)

// claude reads the session files of Claude Code:
// .claude/projects/<folder>/<session>.jsonl and, for helper agents,
// .claude/projects/<folder>/<session>/subagents/.../<name>.jsonl.
type claude struct{ files }

// NewClaude returns the reader for Claude Code.
func NewClaude() Reader { return &claude{newFiles()} }

func (c *claude) Agent() string { return claudeName }

// sessionSource says what a path below home is, or ErrPath.
func sessionSource(path string) (source, []string, error) {
	p, ok := splitPath(path)
	n := len(p)
	if !ok || n < 4 || n > 6+maxFolderDepth || p[0] != ".claude" || p[1] != "projects" {
		return source{}, nil, ErrPath
	}
	stem, ok := strings.CutSuffix(p[n-1], ".jsonl")
	if !ok || !goodID(stem) {
		return source{}, nil, ErrPath
	}
	src := source{stem: stem}
	switch {
	case n == 4:
	case n >= 6 && p[4] == "subagents" && goodID(p[3]):
		src.parent = p[3]
	default:
		return source{}, nil, ErrPath
	}
	return src, p, nil
}

// helpers looks for session files below a subagents folder.
func (s *search) helpers(d *fsx.Dir, rel string, depth int) error {
	return s.each(d, rel, func(e fsx.Entry, path string, st *unix.Stat_t) {
		switch {
		case isDir(st) && depth < maxFolderDepth:
			if sub := s.enter(d, e.Name, path); sub != nil {
				defer sub.Close()
				_ = s.helpers(sub, path, depth+1) // the context is asked again by each
			}
		case isDir(st):
			s.found.Cut = true
		case isLink(st):
			s.found.Unreadable = append(s.found.Unreadable, path)
		default:
			s.file(path, st)
		}
	})
}

func (s *search) project(d *fsx.Dir, rel string) error {
	return s.each(d, rel, func(e fsx.Entry, path string, st *unix.Stat_t) {
		switch {
		case isDir(st):
			session := s.enter(d, e.Name, path)
			if session == nil {
				return
			}
			defer session.Close()
			sub := s.enter(session, "subagents", path+"/subagents")
			if sub == nil {
				return
			}
			defer sub.Close()
			_ = s.helpers(sub, path+"/subagents", 0)
		case isLink(st):
			s.found.Unreadable = append(s.found.Unreadable, path)
		default:
			s.file(path, st)
		}
	})
}

func (c *claude) Discover(ctx context.Context, home string, since time.Time) (Found, error) {
	isSession := func(path string) bool { _, _, err := sessionSource(path); return err == nil }
	return discover(ctx, c.files, home, since, isSession, func(s *search, d *fsx.Dir) error {
		dot := s.enter(d, ".claude", ".claude")
		if dot == nil {
			return nil
		}
		defer dot.Close()
		projects := s.enter(dot, "projects", ".claude/projects")
		if projects == nil {
			return nil
		}
		defer projects.Close()
		return s.each(projects, ".claude/projects", func(e fsx.Entry, path string, st *unix.Stat_t) {
			switch {
			case isDir(st):
				if sub := s.enter(projects, e.Name, path); sub != nil {
					defer sub.Close()
					_ = s.project(sub, path)
				}
			case isLink(st):
				s.found.Unreadable = append(s.found.Unreadable, path)
			}
		})
	})
}

func (c *claude) Read(ctx context.Context, home, path string, from Cursor, keep Keep) (Batch, error) {
	src, parts, err := sessionSource(path)
	if err != nil {
		return Batch{Cursor: from}, err
	}
	return c.follow(ctx, home, parts, from, keep, func(text []byte, _ *Cursor) ([]event, int) {
		return parseLine(text, src, keep)
	})
}
