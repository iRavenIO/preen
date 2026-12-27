package look

// Takes a shell text apart. agentcheck has a splitter too, but it drops pipes,
// redirections and here-documents, which the rules here need.

import "strings"

type word struct {
	s string
	// subs are the commands whose output is part of the word.
	subs []script
}

type redir struct {
	op string // "<", ">", ">>" or "<<<"
	to word
}

type simple struct {
	words  []word
	redirs []redir
	// docs are the bodies of the here-documents given to the command.
	docs []string
	// piped says that the command reads what the one before it writes.
	piped bool
}

type script []*simple

type heredoc struct {
	cmd  *simple
	end  string
	tabs bool
}

type splitter struct {
	text  string
	i     int
	words *int
	wait  []heredoc
	ok    bool
}

// split takes a text apart. ok is false when it cannot: an open quote or
// bracket, or a text that is too long or nested too deep.
func (j *judge) split(text string) (script, bool) {
	if len(text) > maxText {
		return nil, false
	}
	s := &splitter{text: text, words: &j.words, ok: true}
	out := s.script(0, 0)
	return out, s.ok && *s.words <= maxWords
}

// script reads commands until the byte end, which closes a substitution.
func (s *splitter) script(end byte, depth int) script {
	var out script
	cur := &simple{}
	var buf []byte
	var subs []script
	in, redirect, parens := false, "", 0
	endWord := func() {
		if !in {
			return
		}
		w := word{s: string(buf), subs: subs}
		buf, subs, in = buf[:0], nil, false
		*s.words++
		switch redirect {
		case "":
			cur.words = append(cur.words, w)
		case "&": // 2>&1 names no file
		default:
			cur.redirs = append(cur.redirs, redir{redirect, w})
		}
		redirect = ""
	}
	next := func(pipe bool) {
		endWord()
		redirect = ""
		if len(cur.words) > 0 || len(cur.redirs) > 0 {
			out = append(out, cur)
			cur = &simple{piped: pipe}
		} else if !pipe {
			cur.piped = false
		}
	}
	add := func(b ...byte) { in = true; buf = append(buf, b...) }
	sub := func(close byte) {
		if depth >= maxDepth {
			s.ok = false
			return
		}
		from := s.i
		inner := s.script(close, depth+1)
		in = true
		subs = append(subs, inner)
		// The text stays in the word, so that a path next to it is still seen.
		buf = append(buf, '$', '(')
		buf = append(buf, s.text[from:min(s.i, len(s.text))]...)
		buf = append(buf, ')')
	}
	t := s.text
	for ; s.i < len(t) && s.ok; s.i++ {
		if *s.words > maxWords {
			s.ok = false
			break
		}
		c := t[s.i]
		var n byte
		if s.i+1 < len(t) {
			n = t[s.i+1]
		}
		switch c {
		case ' ', '\t', '\r':
			endWord()
		case '\n':
			next(cur.piped && len(cur.words) == 0)
			s.bodies()
		case ';':
			next(false)
		case '|':
			if n == '|' {
				s.i++
				next(false)
				continue
			}
			if n == '&' {
				s.i++
			}
			next(true)
		case '&':
			if n == '>' {
				endWord()
				continue
			}
			if n == '&' {
				s.i++
			}
			next(false)
		case '(':
			parens++
			next(cur.piped)
		case ')':
			if end == ')' && parens == 0 {
				next(false)
				return out
			}
			parens--
			next(false)
		case '`':
			if end == '`' {
				next(false)
				return out
			}
			s.i++
			sub('`')
		case '<', '>':
			if in && strings.Trim(string(buf), "0123456789") == "" {
				buf, in = buf[:0], false
			}
			endWord()
			switch {
			case n == '(':
				s.i += 2
				sub(')')
				endWord()
			case c == '<' && n == '<' && s.i+2 < len(t) && t[s.i+2] == '<':
				s.i += 2
				redirect = "<<<"
			case c == '<' && n == '<':
				s.i += 2
				s.here(cur)
			case n == '&':
				s.i++
				redirect = "&"
			case n == '>' || n == '|':
				s.i++
				redirect = ">>"
			default:
				redirect = string(c)
			}
		case '#':
			if in {
				add(c)
				continue
			}
			for s.i+1 < len(t) && t[s.i+1] != '\n' {
				s.i++
			}
		case '\\':
			if s.i+1 >= len(t) {
				s.ok = false
				break
			}
			s.i++
			if t[s.i] != '\n' {
				add(t[s.i])
			}
		case '\'':
			k := strings.IndexByte(t[s.i+1:], '\'')
			if k < 0 {
				s.ok = false
				break
			}
			add([]byte(t[s.i+1 : s.i+1+k])...)
			s.i += k + 1
		case '"':
			in = true
			closed := false
			for s.i++; s.i < len(t) && s.ok; s.i++ {
				q := t[s.i]
				if q == '"' {
					closed = true
					break
				}
				switch {
				case q == '\\' && s.i+1 < len(t) && strings.IndexByte("\"\\$`\n", t[s.i+1]) >= 0:
					s.i++
					if t[s.i] != '\n' {
						add(t[s.i])
					}
				case q == '$' && s.i+1 < len(t) && t[s.i+1] == '(':
					s.i += 2
					sub(')')
				case q == '`':
					s.i++
					sub('`')
				default:
					add(q)
				}
			}
			if !closed {
				s.ok = false
			}
		case '$':
			if n == '(' {
				s.i += 2
				sub(')')
				continue
			}
			add(c)
		default:
			add(c)
		}
	}
	if end != 0 {
		s.ok = false
	}
	next(false)
	return out
}

// here reads the word that ends a here-document; s.i is on the byte after <<.
func (s *splitter) here(cur *simple) {
	t := s.text
	h := heredoc{cmd: cur}
	if s.i < len(t) && t[s.i] == '-' {
		h.tabs = true
		s.i++
	}
	for s.i < len(t) && (t[s.i] == ' ' || t[s.i] == '\t') {
		s.i++
	}
	var end []byte
	for ; s.i < len(t) && strings.IndexByte(" \t\r\n;&|<>()", t[s.i]) < 0; s.i++ {
		if c := t[s.i]; c != '\'' && c != '"' && c != '\\' {
			end = append(end, c)
		}
	}
	s.i--
	if h.end = string(end); h.end != "" {
		s.wait = append(s.wait, h)
	}
}

// bodies reads the here-documents that wait; s.i is on the end of their line.
// A body without its end runs to the end of the text.
func (s *splitter) bodies() {
	for _, h := range s.wait {
		from := s.i + 1
		to := from
		for from <= len(s.text) {
			k := strings.IndexByte(s.text[from:], '\n')
			if k < 0 {
				k = len(s.text) - from
			}
			l := strings.TrimSuffix(s.text[from:from+k], "\r")
			if h.tabs {
				l = strings.TrimLeft(l, "\t")
			}
			from += k + 1
			if l == h.end {
				break
			}
			to = from
		}
		start := min(s.i+1, len(s.text))
		h.cmd.docs = append(h.cmd.docs, s.text[start:max(start, min(to, len(s.text)))])
		s.i = min(from, len(s.text)+1) - 1
	}
	s.wait = s.wait[:0]
}
