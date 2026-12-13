package cache

import (
	"os"
	"strconv"
	"strings"
)

// availableMemory returns MemAvailable from /proc/meminfo, in KiB.
func availableMemory() (bool, string, int) {
	memErr := "Failed to read free memory. Make sure I have access to `/proc/meminfo`?"

	// How much memory is currently free?
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return false, memErr, 0
	}

	// find the MemAvailable line by its label rather than its position
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "MemAvailable:" {
			memAvail, err := strconv.Atoi(fields[1])
			if err != nil {
				return false, memErr, 0
			}
			return true, "", memAvail
		}
	}

	return false, memErr, 0
}
