package paths

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// A browser that has a protected folder keeps each release channel (Beta,
// Dev, Canary, Nightly and whatever comes next) in a folder beside it, named
// after it. Such a folder holds passwords and bookmarks like the stable one, so
// a folder of that form is protected as soon as it exists.

// channelForms says, for a folder below the home, which beginnings of a name in
// it make a channel folder. A match can only refuse more.
var channelForms = []struct {
	parent string
	starts []string
}{
	{"Library/Application Support/Google", []string{"Chrome ", "Chrome-"}},
	{"Library/Application Support", []string{"Microsoft Edge ", "Vivaldi ", "com.operasoftware."}},
	{"Library/Application Support/BraveSoftware", []string{"Brave-Browser ", "Brave-Browser-"}},
}

// channelFolders gives the channel folders that exist below home, written as
// entries of the protected lists are.
func channelFolders(home string) []string {
	var out []string
	for _, form := range channelForms {
		names, err := os.ReadDir(filepath.Join(home, form.parent))
		// A folder that cannot be listed may hold a channel: protect it whole.
		// The names that were read still count.
		if err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
			out = append(out, "~/"+form.parent)
		}
		for _, n := range names {
			folded := fold(n.Name())
			for _, start := range form.starts {
				if len(folded) > len(start) && strings.EqualFold(folded[:len(start)], start) {
					out = append(out, "~/"+form.parent+"/"+n.Name())
					break
				}
			}
		}
	}
	return out
}
