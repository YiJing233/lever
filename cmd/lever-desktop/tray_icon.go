package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
)

type trayIconVisual int

const (
	trayIconIdle trayIconVisual = iota
	trayIconRunning
	trayIconAttention
	trayIconUnread
)

func trayVisualForSummary(s TrayStatusSummary) trayIconVisual {
	switch {
	case s.PendingCount > 0:
		return trayIconAttention
	case s.RunningCount > 0:
		return trayIconRunning
	case s.UnreadCount > 0:
		return trayIconUnread
	default:
		return trayIconIdle
	}
}

// renderTrayIconPNG generates a crisp 36x36px (@2x 18pt) menu bar icon featuring
// Lever's bold italic "L" monogram, optionally compositing a top-right status dot
// with a transparent halo cutout.
//
// When template is true (idle state on macOS), pure black pixels are drawn so AppKit
// tints the glyph automatically for light/dark menu bars and highlights.
// When template is false (status dot present), the glyph ink adapts to darkMenuBar
// while the status dot keeps its semantic color.
func renderTrayIconPNG(visual trayIconVisual, darkMenuBar bool) ([]byte, bool) {
	const (
		size   = 36
		sample = 4 // 4x4 supersampling for razor-sharp Retina anti-aliasing
	)
	template := visual == trayIconIdle

	var ink color.NRGBA
	if template || !darkMenuBar {
		ink = color.NRGBA{R: 0, G: 0, B: 0, A: 255}
	} else {
		ink = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	}

	var dotColor color.NRGBA
	hasDot := false
	switch visual {
	case trayIconAttention:
		hasDot = true
		dotColor = color.NRGBA{R: 255, G: 159, B: 10, A: 255} // macOS system orange (#FF9F0A)
	case trayIconRunning:
		hasDot = true
		dotColor = color.NRGBA{R: 48, G: 209, B: 88, A: 255} // macOS system green (#30D158)
	case trayIconUnread:
		hasDot = true
		if darkMenuBar {
			dotColor = color.NRGBA{R: 100, G: 210, B: 255, A: 255}
		} else {
			dotColor = color.NRGBA{R: 0, G: 122, B: 255, A: 255}
		}
	}

	// Normalized 18pt geometry (scaled to 36px at 2x):
	// Bold italic "L" matching Lever's wordmark angle (~11.5 deg slant).
	// Subtle status dot sits at top-right (14.4pt, 4.1pt) with 1.8pt radius and transparent rim.
	const (
		dotCX    = 28.8
		dotCY    = 8.2
		dotR     = 3.6
		cutoutR  = 5.2
		invCount = 1.0 / float64(sample*sample)
	)

	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for py := 0; py < size; py++ {
		for px := 0; px < size; px++ {
			var rSum, gSum, bSum, aSum float64
			for sy := 0; sy < sample; sy++ {
				y := float64(py) + (float64(sy)+0.5)/float64(sample)
				for sx := 0; sx < sample; sx++ {
					x := float64(px) + (float64(sx)+0.5)/float64(sample)
					if hasDot {
						dx := x - dotCX
						dy := y - dotCY
						dist2 := dx*dx + dy*dy
						if dist2 <= dotR*dotR {
							rSum += float64(dotColor.R)
							gSum += float64(dotColor.G)
							bSum += float64(dotColor.B)
							aSum += float64(dotColor.A)
							continue
						}
						if dist2 <= cutoutR*cutoutR {
							// Transparent rim around the status dot.
							continue
						}
					}
					if insideLeverMonogram(x, y) {
						rSum += float64(ink.R)
						gSum += float64(ink.G)
						bSum += float64(ink.B)
						aSum += float64(ink.A)
					}
				}
			}
			a := aSum * invCount
			if a < 0.5 {
				continue
			}
			// Every opaque hit contributes alpha=255, so hitCount = aSum / 255.
			hitCount := aSum / 255.0
			r := clampByte(math.Round(rSum / hitCount))
			g := clampByte(math.Round(gSum / hitCount))
			b := clampByte(math.Round(bSum / hitCount))
			img.SetNRGBA(px, py, color.NRGBA{
				R: r,
				G: g,
				B: b,
				A: clampByte(math.Round(a)),
			})
		}
	}

	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes(), template
}

// insideLeverMonogram tests whether (x, y) in a 36x36 coordinate system lies inside
// Lever's bold italic "L" glyph (rounded-corner sheared L with strong optical balance).
func insideLeverMonogram(x, y float64) bool {
	// Inverse shear around vertical center (y = 18) to match Lever's ~12 deg italic tilt:
	// top shifts right (+x), bottom shifts left (-x).
	const shear = 0.21
	ux := x + (y-18.0)*shear
	uy := y

	// Vertical stem: rounded rect [9.6..16.0] x [6.2..29.6], corner radius 1.6
	if insideRoundedRect(ux, uy, 9.6, 6.2, 16.0, 29.6, 1.6) {
		return true
	}
	// Bottom horizontal bar: rounded rect [9.6..28.2] x [23.6..29.6], corner radius 1.6
	if insideRoundedRect(ux, uy, 9.6, 23.6, 28.2, 29.6, 1.6) {
		return true
	}
	return false
}

func insideRoundedRect(x, y, x0, y0, x1, y1, r float64) bool {
	if x < x0 || x > x1 || y < y0 || y > y1 {
		return false
	}
	cx := math.Max(x0+r, math.Min(x, x1-r))
	cy := math.Max(y0+r, math.Min(y, y1-r))
	dx := x - cx
	dy := y - cy
	return dx*dx+dy*dy <= r*r
}

func clampByte(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(v)
}

// formatTrayTitle returns the optional compact text shown next to the macOS menu bar icon.
func formatTrayTitle(mode string, s TrayStatusSummary) string {
	switch mode {
	case trayStatusTextCounts:
		switch {
		case s.PendingCount > 0 && s.RunningCount > 0:
			return fmt.Sprintf(" %d·%d", s.PendingCount, s.RunningCount)
		case s.PendingCount > 0:
			return fmt.Sprintf(" %d", s.PendingCount)
		case s.RunningCount > 0:
			return fmt.Sprintf(" %d", s.RunningCount)
		case s.UnreadCount > 0:
			return fmt.Sprintf(" %d", s.UnreadCount)
		default:
			return ""
		}
	case trayStatusTextQuota:
		if s.LowestQuotaPercent < 0 {
			return ""
		}
		return fmt.Sprintf(" %d%%", s.LowestQuotaPercent)
	case trayStatusTextToday:
		if s.TodayCostUSD >= 0.005 {
			if s.TodayCostUSD >= 100 {
				return fmt.Sprintf(" $%.0f", s.TodayCostUSD)
			}
			if s.TodayCostUSD >= 10 {
				return fmt.Sprintf(" $%.1f", s.TodayCostUSD)
			}
			return fmt.Sprintf(" $%.2f", s.TodayCostUSD)
		}
		if s.TodayTokens > 0 {
			return " " + formatCompactTokens(s.TodayTokens)
		}
		return ""
	default:
		// Icon-only mode stays completely quiet unless attention requires action?
		// Keep icon-only strictly icon-only (the status dot already indicates attention).
		return ""
	}
}

func formatCompactTokens(tokens int64) string {
	switch {
	case tokens >= 1_000_000_000:
		return fmt.Sprintf("%.1fB", float64(tokens)/1_000_000_000)
	case tokens >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(tokens)/1_000_000)
	case tokens >= 1_000:
		return fmt.Sprintf("%.0fK", float64(tokens)/1_000)
	default:
		return fmt.Sprintf("%d", tokens)
	}
}

func formatTrayTooltip(s TrayStatusSummary, zh bool) string {
	var parts []string
	if zh {
		if s.PendingCount > 0 {
			parts = append(parts, fmt.Sprintf("%d 项待处理", s.PendingCount))
		}
		if s.RunningCount > 0 {
			parts = append(parts, fmt.Sprintf("%d 个运行中", s.RunningCount))
		}
		if s.UnreadCount > 0 {
			parts = append(parts, fmt.Sprintf("%d 条未读", s.UnreadCount))
		}
		if len(parts) == 0 {
			return "Lever"
		}
		return "Lever · " + strings.Join(parts, " · ")
	}
	if s.PendingCount > 0 {
		parts = append(parts, fmt.Sprintf("%d needs attention", s.PendingCount))
	}
	if s.RunningCount > 0 {
		parts = append(parts, fmt.Sprintf("%d running", s.RunningCount))
	}
	if s.UnreadCount > 0 {
		parts = append(parts, fmt.Sprintf("%d unread", s.UnreadCount))
	}
	if len(parts) == 0 {
		return "Lever"
	}
	return "Lever · " + strings.Join(parts, " · ")
}
