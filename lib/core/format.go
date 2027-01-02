package core

import "fmt"

// HumanSize formats a size in bytes with at most four significant digits.
func HumanSize(size uint64) string {
	units := []string{"B", "kB", "MB", "GB", "TB", "PB", "EB"}
	i := 0
	n := float64(size)
	// From 999.95 the rounding to four digits would give 1000.
	for n >= 999.95 && i < len(units)-1 {
		n /= 1000
		i++
	}
	return fmt.Sprintf("%.4g %s", n, units[i])
}
