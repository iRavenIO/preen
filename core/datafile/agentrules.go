package datafile

import (
	"crypto/ed25519"
	"fmt"

	"github.com/iRavenIO/preen/core/agentcheck"
)

// AgentRulesKind is the kind of the data file of the check of agent files.
const AgentRulesKind = "agent-rules"

// AgentRulesSpec says how an agent-rules file is checked.
var AgentRulesSpec = Spec{Encoding: EncodingBinary, Raw: AgentRulesValidator}

// DecodeAgentRules checks the body of an agent-rules file. The checks are
// those of agentcheck.ParseData; a fault refuses the whole file.
func DecodeAgentRules(body []byte) (agentcheck.Data, error) {
	d, err := agentcheck.ParseData(body)
	if err != nil {
		return agentcheck.Data{}, badEntry("%v", err)
	}
	return d, nil
}

// AgentRulesValidator is DecodeAgentRules without the result.
func AgentRulesValidator(body []byte) error {
	_, err := DecodeAgentRules(body)
	return err
}

// LoadAgentRules gives the rules and places of the check of agent files, and
// the version of the file they come from. There is no other source: without a
// usable file the caller gets an error and must say that the rules are missing.
func LoadAgentRules(p Places, preenVersion string) (agentcheck.Data, int64, error) {
	return loadAgentRules(p, preenVersion, activeKey())
}

func loadAgentRules(p Places, preenVersion string, pub ed25519.PublicKey) (agentcheck.Data, int64, error) {
	l, err := load(p, AgentRulesKind, preenVersion, pub, AgentRulesSpec)
	if err == nil {
		var d agentcheck.Data
		if d, err = DecodeAgentRules(l.Raw); err == nil {
			return d, l.Header.Version, nil
		}
	}
	return agentcheck.Data{}, 0, fmt.Errorf("the rules of the agent check are missing or not usable: %w", err)
}
