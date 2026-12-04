//go:build !darwin && !linux

package device

import "lever/internal/model"

func collectPlatformMetrics(_ *model.SystemMetrics, _ string) {}
