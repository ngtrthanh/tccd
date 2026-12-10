package web

import (
	"fmt"
	"html/template"
	"math"
	"strings"
)

// ChartSeries is one bar series of the monthly chart.
type ChartSeries struct {
	Name   string
	Color  string
	Values []int64
}

// GroupedBarChart renders a dependency-free SVG bar chart of monthly amounts.
func GroupedBarChart(labels []string, series []ChartSeries, height int) template.HTML {
	if len(labels) == 0 || len(series) == 0 {
		return template.HTML("<p class=\"muted\">Chưa có dữ liệu.</p>")
	}
	if height <= 0 {
		height = 260
	}
	const padL, padR, padT, padB = 78, 14, 34, 34
	width := 120 + len(labels)*72
	if width < 640 {
		width = 640
	}
	plotW := float64(width - padL - padR)
	plotH := float64(height - padT - padB)

	var maxV float64
	for _, s := range series {
		for _, v := range s.Values {
			if f := math.Abs(float64(v)); f > maxV {
				maxV = f
			}
		}
	}
	if maxV == 0 {
		maxV = 1
	}
	top := niceCeil(maxV)

	var b strings.Builder
	fmt.Fprintf(&b, `<svg class="chart" viewBox="0 0 %d %d" role="img" xmlns="http://www.w3.org/2000/svg">`, width, height)

	// legend
	lgX := padL
	for _, s := range series {
		fmt.Fprintf(&b, `<rect x="%d" y="8" width="12" height="12" rx="3" fill="%s"/>`, lgX, s.Color)
		fmt.Fprintf(&b, `<text x="%d" y="18" class="c-legend">%s</text>`, lgX+17, template.HTMLEscapeString(s.Name))
		lgX += 30 + len([]rune(s.Name))*7
	}

	// grid + y labels
	steps := 4
	for i := 0; i <= steps; i++ {
		v := top * float64(i) / float64(steps)
		y := padT + plotH - plotH*float64(i)/float64(steps)
		fmt.Fprintf(&b, `<line x1="%d" y1="%.1f" x2="%d" y2="%.1f" class="c-grid"/>`, padL, y, width-padR, y)
		fmt.Fprintf(&b, `<text x="%d" y="%.1f" class="c-axis" text-anchor="end">%s</text>`,
			padL-8, y+4, shortVND(int64(v)))
	}

	groupW := plotW / float64(len(labels))
	barW := groupW * 0.62 / float64(len(series))
	if barW > 26 {
		barW = 26
	}
	for gi, label := range labels {
		gx := float64(padL) + groupW*float64(gi)
		for si, s := range series {
			if gi >= len(s.Values) {
				continue
			}
			v := float64(s.Values[gi])
			h := plotH * math.Abs(v) / top
			if h < 0.8 && v != 0 {
				h = 0.8
			}
			x := gx + groupW/2 - barW*float64(len(series))/2 + barW*float64(si)
			y := padT + plotH - h
			fmt.Fprintf(&b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="2.5" fill="%s"><title>%s · %s: %s</title></rect>`,
				x, y, barW, h, s.Color, template.HTMLEscapeString(label), template.HTMLEscapeString(s.Name), vnd(int64(v)))
		}
		fmt.Fprintf(&b, `<text x="%.1f" y="%d" class="c-axis" text-anchor="middle">%s</text>`,
			gx+groupW/2, height-12, template.HTMLEscapeString(label))
	}
	b.WriteString(`</svg>`)
	return template.HTML(b.String())
}

func niceCeil(v float64) float64 {
	if v <= 0 {
		return 1
	}
	exp := math.Pow(10, math.Floor(math.Log10(v)))
	norm := v / exp
	switch {
	case norm <= 1:
		return exp
	case norm <= 2:
		return 2 * exp
	case norm <= 2.5:
		return 2.5 * exp
	case norm <= 5:
		return 5 * exp
	default:
		return 10 * exp
	}
}

// shortVND renders 1.234.567 as "1,2 tr" / "1,25 tỷ" for chart axes.
func shortVND(v int64) string {
	neg := v < 0
	f := math.Abs(float64(v))
	if neg {
		f = -f
	}
	var out string
	switch {
	case math.Abs(f) >= 1e9:
		out = fmt.Sprintf("%.2f tỷ", f/1e9)
	case math.Abs(f) >= 1e6:
		out = fmt.Sprintf("%.0f tr", f/1e6)
	case math.Abs(f) >= 1e3:
		out = fmt.Sprintf("%.0f ng", f/1e3)
	default:
		out = fmt.Sprintf("%.0f", f)
	}
	return strings.ReplaceAll(out, ".", ",")
}
