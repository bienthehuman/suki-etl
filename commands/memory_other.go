//go:build !unix

package commands

import "os"

// peakMemory isn't measured here, so it returns 0.
func peakMemory(*os.ProcessState) int { return 0 }
