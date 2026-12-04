//go:build darwin

package device

import (
	"bytes"
	"context"
	"math"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"lever/internal/model"
)

var (
	darwinLoadRE = regexp.MustCompile(`\{\s*([0-9.]+)`)
	darwinBootRE = regexp.MustCompile(`sec\s*=\s*(\d+)`)
)

func collectPlatformMetrics(m *model.SystemMetrics, diskPath string) {
	// 1. Disk usage via syscall.Statfs.
	var st syscall.Statfs_t
	if err := syscall.Statfs(diskPath, &st); err == nil {
		bsize := uint64(st.Bsize)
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

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	// 2. Total physical RAM, loadavg, and boot time in a single sysctl call.
	if out, err := exec.CommandContext(ctx, "/usr/sbin/sysctl", "-n", "hw.memsize", "vm.loadavg", "kern.boottime").Output(); err == nil {
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		if len(lines) >= 1 {
			if total, err := strconv.ParseUint(strings.TrimSpace(lines[0]), 10, 64); err == nil {
				m.MemTotalBytes = total
			}
		}
		if len(lines) >= 2 {
			if match := darwinLoadRE.FindStringSubmatch(lines[1]); len(match) == 2 {
				if v, err := strconv.ParseFloat(match[1], 64); err == nil {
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
		if len(lines) >= 3 {
			if match := darwinBootRE.FindStringSubmatch(lines[2]); len(match) == 2 {
				if sec, err := strconv.ParseInt(match[1], 10, 64); err == nil {
					nowSec := time.Now().Unix()
					if nowSec > sec {
						m.UptimeSeconds = uint64(nowSec - sec)
					}
				}
			}
		}
	}

	// 3. Active + Wired + Compressed memory via vm_stat.
	if out, err := exec.CommandContext(ctx, "/usr/bin/vm_stat").Output(); err == nil {
		pageSize := uint64(4096)
		var active, wired, compressed uint64
		for _, line := range strings.Split(string(bytes.TrimSpace(out)), "\n") {
			if strings.Contains(line, "page size of") {
				parts := strings.Fields(line)
				for i, p := range parts {
					if p == "of" && i+1 < len(parts) {
						if ps, err := strconv.ParseUint(parts[i+1], 10, 64); err == nil && ps > 0 {
							pageSize = ps
						}
					}
				}
				continue
			}
			k, v, ok := strings.Cut(line, ":")
			if !ok {
				continue
			}
			numStr := strings.TrimSuffix(strings.TrimSpace(v), ".")
			n, err := strconv.ParseUint(numStr, 10, 64)
			if err != nil {
				continue
			}
			switch strings.TrimSpace(k) {
			case "Pages active":
				active = n
			case "Pages wired down":
				wired = n
			case "Pages occupied by compressor":
				compressed = n
			}
		}
		used := (active + wired + compressed) * pageSize
		if m.MemTotalBytes > 0 && used > m.MemTotalBytes {
			used = m.MemTotalBytes
		}
		m.MemUsedBytes = used
	}
}
