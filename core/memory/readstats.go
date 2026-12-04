package memory

// ReadStats reads the memory figures alone, without the process list and
// without keeping a snapshot. It needs no special rights and changes nothing.
func ReadStats() (Stats, error) {
	raw, err := readKernel()
	if err != nil {
		return Stats{}, err
	}
	return statsFrom(raw)
}
