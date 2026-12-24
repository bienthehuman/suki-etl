//go:build unix

package commands

import (
	"os"
	"runtime"
	"syscall"
)

// peakMemory returns the most memory an ended process used, in megabytes.
func peakMemory(state *os.ProcessState) int {
	usage, ok := state.SysUsage().(*syscall.Rusage)
	if !ok {
		return 0
	}
	kilobytes := int64(usage.Maxrss)
	if runtime.GOOS == "darwin" || runtime.GOOS == "ios" {
		kilobytes /= 1024
	}

	return int((kilobytes + 1023) / 1024)
}
