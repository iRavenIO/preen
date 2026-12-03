//go:build !darwin

package plistcf

func reads([]byte) (bool, error) { return false, ErrUnavailable }
