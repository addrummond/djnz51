package mcs51

import (
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

func physicalMemory() uint64 {
	var info unix.Sysinfo_t
	var size uint64
	if unix.Sysinfo(&info) == nil {
		size = uint64(info.Totalram) * uint64(info.Unit)
	}
	// Container mounts can expose host RAM through sysinfo. Respect a
	// smaller cgroup v2 or v1 capacity when the mount reports one.
	for _, path := range []string{"/sys/fs/cgroup/memory.max", "/sys/fs/cgroup/memory/memory.limit_in_bytes"} {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		if n, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64); err == nil && n > 0 && n < size {
			size = n
		}
	}
	return size
}
