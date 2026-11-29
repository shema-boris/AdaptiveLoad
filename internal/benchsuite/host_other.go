//go:build !windows

package benchsuite

import (
	"os"
	"strings"
)

func hostInfo() map[string]any {
	info := make(map[string]any)
	for _, spec := range [][3]string{{"/proc/cpuinfo", "model name", "processor"}, {"/proc/meminfo", "MemTotal", "physical_memory"}} {
		data, err := os.ReadFile(spec[0])
		if err != nil {
			continue
		}
		for line := range strings.SplitSeq(string(data), "\n") {
			key, value, found := strings.Cut(line, ":")
			if found && strings.TrimSpace(key) == spec[1] {
				info[spec[2]] = strings.TrimSpace(value)
				break
			}
		}
	}
	return info
}
