//go:build darwin

package small

import (
	"strconv"
	"strings"
	"syscall"
)

// AppleSupported: macOS 26 = Darwin 25 (Foundation Models).
func AppleSupported() bool {
	rel, err := syscall.Sysctl("kern.osrelease")
	if err != nil {
		return false
	}
	major, _ := strconv.Atoi(strings.Split(rel, ".")[0])
	return major >= 25
}
