package serve

import (
	"path/filepath"
	"sync"
	"time"

	"github.com/iRavenIO/preen/core/agentcheck"
	"github.com/iRavenIO/preen/core/agentlog/look"
	"github.com/iRavenIO/preen/core/datafile"
)

// wordsAge is how long the words of the data file are used before the file is
// read again. A watch collects every few seconds.
const wordsAge = time.Minute

// alWordsCache keeps the words of the data file between two collections.
type alWordsCache struct {
	mu    sync.Mutex
	at    time.Time
	home  string
	words *look.Words
}

// AgentLogWords reads the words of the signed agent rules for the history of
// actions, from the slot below home and from the app. Without a usable file it
// gives nil, and the rules keep the words of the code.
func AgentLogWords(home, version string) *look.Words {
	p := datafile.DefaultPlaces(datafile.AgentRulesKind, false)
	p.Slot = filepath.Join(home, "Library", "Application Support", "Preen", "data")
	return wordsFrom(func(v string) (agentcheck.Data, int64, error) { return datafile.LoadAgentRules(p, v) }, version)
}

func wordsFrom(load func(string) (agentcheck.Data, int64, error), version string) *look.Words {
	d, _, err := load(version)
	if err != nil {
		return nil
	}
	return look.NewWords(d.Look)
}

func (s *server) alWords(home string) *look.Words {
	c := &s.alRules
	c.mu.Lock()
	defer c.mu.Unlock()
	if now := s.alNow(); c.home != home || c.at.IsZero() || now.Sub(c.at) >= wordsAge || now.Before(c.at) {
		if s.agLoad != nil {
			c.words = wordsFrom(s.agLoad, s.version)
		} else {
			c.words = AgentLogWords(home, s.version)
		}
		c.at, c.home = now, home
	}
	return c.words
}
