//go:build !preentest

package root

// wifiVet asks that a Wi-Fi tool is a program of the sealed system volume.
func wifiVet(path string) error { return vetSealedBinary(path) }
