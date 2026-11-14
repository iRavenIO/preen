package apps

import (
	"errors"
	"fmt"

	"gitlab.com/koushamad/preen/core/fsx"
)

const (
	// containerMetadataFile is the file inside a container folder that tells
	// which app the container belongs to.
	containerMetadataFile = ".com.apple.containermanagerd.metadata.plist"
	// containerIDKey is the key of that file that holds the bundle id.
	containerIDKey = "MCMMetadataIdentifier"
	// maxContainerPlist is the largest metadata file that is read. These
	// files are a few hundred bytes; a larger one counts as unreadable.
	maxContainerPlist = 64 << 10
)

// ErrNoContainerMetadata means the container folder holds no metadata file.
// It is not a failure: such a container simply has no container id, and only
// its name can tie it to an app.
var ErrNoContainerMetadata = errors.New("apps: container has no metadata file")

// ReadContainerID returns the bundle id that the metadata of the container
// folder called name inside parent names (the key MCMMetadataIdentifier).
//
// The folder is opened through parent with no link allowed, the metadata file
// is opened through the folder's handle with no link allowed, read to at most
// 64 KiB and parsed in memory: no path is handed to CoreFoundation, and the
// depth of the path does not matter.
//
// A missing metadata file gives ErrNoContainerMetadata. Every other failure is
// a different error: a link in the way, a file that is not a regular file, a
// file over the size limit, bytes that are not a dictionary, a missing key,
// or a value that is not a non-empty string. A caller must treat those as
// "unreadable", never as "no id".
func ReadContainerID(parent *fsx.Dir, name string) (id string, err error) {
	d, err := parent.OpenDir(name)
	if err != nil {
		return "", fmt.Errorf("container %s: %w", name, err)
	}
	defer d.Close()
	data, found, err := readPlistMax(d, maxContainerPlist, containerMetadataFile)
	if err != nil {
		return "", fmt.Errorf("container %s: %w", name, err)
	}
	if !found {
		return "", ErrNoContainerMetadata
	}
	id, err = parseStringKey(data, containerIDKey, "container "+name+" metadata")
	if err != nil {
		return "", err
	}
	// The id is kept as written, not trimmed as Info.plist ids are: a padded
	// id then matches no app and, failing the id shape, is no leftover.
	if id == "" {
		return "", fmt.Errorf("container %s metadata: %s is empty", name, containerIDKey)
	}
	return id, nil
}
