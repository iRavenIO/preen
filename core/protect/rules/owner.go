//go:build !preentest

package rules

// fileOwnerOK reports whether a rule file may be owned by this uid: only root.
func fileOwnerOK(uid uint32) bool { return uid == 0 }

// dirAllowed: a release build reads only Apple's folder.
func dirAllowed(dir string) bool { return dir == XProtectDir }
