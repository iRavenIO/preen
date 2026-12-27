//go:build preentest

package codesig

// FactsForTest makes the facts of a signature with a team id, which no reader
// of a test build can read from a real bundle. It exists only in a test build.
func FactsForTest(kind Kind, identifier, cdhash, signedBy, team string) Facts {
	return Facts{Kind: kind, Identifier: identifier, CDHash: cdhash, SignedBy: signedBy, Valid: kind != Unsigned && kind != Broken && kind != Unknown, team: teamPtr(team)}
}
