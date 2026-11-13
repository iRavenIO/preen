package paths

// Protected returns copies of the two protected lists as written, with "~".
// The catalogue uses them to check its patterns when it loads.
func Protected() (subtree, root []string) {
	return append([]string(nil), subtreeProtected...), append([]string(nil), rootProtected...)
}
