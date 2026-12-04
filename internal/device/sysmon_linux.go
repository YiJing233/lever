//go:build linux

package device

import (
	"math"
	"os"
	"strconv"
	"strings"
	"syscall"

	"lever/internal/model"
)

func collectPlatformMetrics(m *model.SystemMetrics, diskPath string) {
	// 1. Disk usage via syscall.Statfs.
	var st syscall.Statfs_t
	if err := syscall.Statfs(diskPath, &st); err == nil {
		bsize := uint64(st.Bsize)
		if st.Frsize > 0 {
			bsize = uint64(st.Frsize)
		}
		total := st.Blocks * bsize
		free := st.Bavail * bsize
		used := uint64(0)
		if total > free {
			used = total - free
		}
		m.DiskTotalBytes = total
		m.DiskFreeBytes = free
		m.DiskUsedBytes = used
	}

	// 2. Load average from /proc/loadavg.
	if raw, err := os.ReadFile("/proc/loadavg"); err == nil {
		fields := strings.Fields(string(raw))
		if len(fields) >= 1 {
			if v, err := strconv.ParseFloat(fields[0], 64); err == nil {
				m.LoadAvg1 = math.Round(v*100) / 100
				if m.CPUCores > 0 {
					pct := (v / float64(m.CPUCores)) * 100
					if pct > 100 {
						pct = 100
					}
					m.CPUUsagePercent = math.Round(pct*10) / 10
				}
			}
		}
	}

	// 3. Memory from /proc/meminfo.
	if raw, err := os.ReadFile("/proc/meminfo"); err == nil {
		var totalKB, availKB uint64
		for _, line := range strings.Split(string(raw), "\n") {
			fields := strings.Fields(line)
			if len(fields) < 2 {
				continue
			}
			v, err := strconv.ParseUint(fields[1], 10, 64)
			if err != nil {
				continue
			}
			switch fields[0] {
			case "MemTotal:":
				totalKB = v
			case "MemAvailable:":
				availKB = v
			}
		}
		m.MemTotalBytes = totalKB * 1024
		if totalKB >= availKB {
			m.MemUsedBytes = (totalKB - availKB) * 1024
		}
	}

	// 4. Uptime from /proc/uptime.
	if raw, err := os.ReadFile("/proc/uptime"); err == nil {
		fields := strings.Fields(string(raw))
		if len(fields) >= 1 {
			if v, err := strconv.ParseFloat(fields[0], 64); err == nil && v >= 0 {
				m.UptimeSeconds = uint64(v)
			}
		}
	}
}
