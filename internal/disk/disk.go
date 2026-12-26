// Package disk parses human-readable size limits and reports free space.
package disk

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// ParseSize parses "2GB", "500MB", "1.5G", "0" or an empty string. Units are
// 1024-based; a value without a unit is bytes. Zero (or empty) disables a limit.
func ParseSize(s string) (int64, error) {
	orig := s
	s = strings.ToUpper(strings.TrimSpace(s))
	if s == "" || s == "0" {
		return 0, nil
	}
	// Accept the IEC spellings too: 2GiB == 2GB here.
	s = strings.NewReplacer("TIB", "TB", "GIB", "GB", "MIB", "MB", "KIB", "KB").Replace(s)

	mult := int64(1)
	for _, unit := range []struct {
		suffix string
		mult   int64
	}{
		{"TB", 1 << 40},
		{"GB", 1 << 30},
		{"MB", 1 << 20},
		{"KB", 1 << 10},
		{"T", 1 << 40},
		{"G", 1 << 30},
		{"M", 1 << 20},
		{"K", 1 << 10},
		{"B", 1},
	} {
		if strings.HasSuffix(s, unit.suffix) {
			mult = unit.mult
			s = strings.TrimSpace(strings.TrimSuffix(s, unit.suffix))
			break
		}
	}

	value, err := strconv.ParseFloat(s, 64)
	if err != nil || value < 0 {
		return 0, fmt.Errorf("invalid size %q: use values like 2GB or 500MB", strings.TrimSpace(orig))
	}
	return int64(math.Round(value * float64(mult))), nil
}

// Free reports the free and total bytes of the filesystem holding path.
func Free(path string) (free, total int64, err error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return 0, 0, err
	}
	bs := uint64(st.Bsize)
	return int64(st.Bavail * bs), int64(st.Blocks * bs), nil
}
