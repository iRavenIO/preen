//go:build preentest

package catalogue

// SetModuleReadyForTest marks a module of the catalogue ready or not, so that a
// test can ask what the engine does when a module that is not ready yet is. It
// exists only in test builds and changes this catalogue only.
func SetModuleReadyForTest(c *Catalogue, id string, ready bool) {
	for i := range c.modules {
		if c.modules[i].ID == id {
			c.modules[i].Ready = ready
		}
	}
}
