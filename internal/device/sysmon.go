package device

import (
	"os"
	"runtime"
	"time"

	"lever/internal/model"
)

// CollectSystemMetrics samples CPU/load, memory, disk usage (for diskPath or
// home directory), and host uptime using lightweight OS-native probes.
func CollectSystemMetrics(diskPath string) model.SystemMetrics {
	if diskPath == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			diskPath = home
		} else {
			diskPath = "/"
		}
	}
	m := model.SystemMetrics{
		CPUCores:    runtime.NumCPU(),
		DiskPath:    diskPath,
		CollectedAt: time.Now().UTC().Format(time.RFC3339),
	}
	collectPlatformMetrics(&m, diskPath)
	return m
}
