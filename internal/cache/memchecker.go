package cache

import (
	"os/exec"
	"strconv"
	"strings"
)

func availableMemory() (bool, string, int) {
	memErr := "Failed to read free memory. Make sure I have access to `/proc/meminfo`?"

	// How much memory is currently free?
	aMemCmd := exec.CommandContext(nil, "cat", "/proc/meminfo")
	out, err := aMemCmd.CombinedOutput()

	if err != nil {
		return false, memErr, 0
	}

	outlines := strings.Split(string(out), "\n")
	memAvail, err := strconv.Atoi(strings.Fields(outlines[2])[1])
	if err != nil {
		return false, memErr, 0
	}

	return true, "", memAvail
}
