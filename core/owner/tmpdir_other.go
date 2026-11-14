//go:build !darwin

package owner

import "errors"

func systemTempDir() (string, error) {
	return "", errors.New("owner: no system temporary folder on this platform")
}
