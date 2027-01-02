package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"nserv/internal/metrics"
)

// Each chart has this many points, whatever its range.
const chartPoints = 90

// Range is a period to show. Its length is a multiple of chartPoints seconds.
type Range struct {
	Name   string
	Length time.Duration
}

var ranges = []Range{{"15m", 15 * time.Minute}, {"1h", time.Hour}, {"6h", 6 * time.Hour}, {"24h", 24 * time.Hour}}

// Steam query ports published in games/<game>/compose.yml.
var queryPorts = map[string]int{"enshrouded": 15637, "vrising": 9877}

type measure struct {
	metric metrics.Metric
	title  string
	help   string
	format func(float64) string
	// top is the lowest top of the scale: small values must not look like peaks.
	top float64
}

type measureGroup struct {
	title    string
	measures []measure
}

func percent(v float64) string {
	if v > 0 && v < 9.95 {
		return fmt.Sprintf("%.1f%%", v)
	}
	return fmt.Sprintf("%.0f%%", v)
}

func bytesSize(v float64) string { return size(int64(v)) }
func bytesRate(v float64) string { return size(int64(v)) + "/s" }

func duration(v float64) string {
	if v < 9.95 {
		return fmt.Sprintf("%.1f ms", v)
	}
	return fmt.Sprintf("%.0f ms", v)
}

func perSecond(v float64) string {
	if v > 0 && v < 9.95 {
		return fmt.Sprintf("%.1f/s", v)
	}
	return fmt.Sprintf("%.0f/s", v)
}

var measureGroups = []measureGroup{
	{"Processor", []measure{
		{metrics.Thread, "Busiest thread", "In % of one core. Near 100%, the program is limited by the speed of a single core: more cores would not help.", percent, 100},
		{metrics.CPU, "All cores", "Average of the cores. It can look fine while one of them is full.", percent, 100},
		{metrics.Core, "Busiest core", "The most loaded core at each moment.", percent, 100},
		{metrics.Steal, "Steal", "CPU time that the hosting provider gave to other customers. It should stay near 0.", percent, 10},
		{metrics.CPUPressure, "Waiting for the CPU", "Share of the time when at least one program had to wait for a free core.", percent, 10},
	}},
	{"Memory and disk", []measure{
		{metrics.Memory, "Memory", "Used by programs, out of the memory of the VPS. The disk cache is not counted.", bytesSize, 0},
		{metrics.Swap, "Swap", "Memory moved to the disk, which is much slower. A problem if it grows while playing.", bytesSize, 1 << 30},
		{metrics.MemoryPressure, "Waiting for memory", "Share of the time when a program was slowed down by a lack of memory.", percent, 10},
		{metrics.IOWait, "Idle because of the disk", "CPU time with nothing else to do than wait for the disk.", percent, 10},
		{metrics.IOPressure, "Waiting for the disk", "Share of the time when at least one program waited for the disk.", percent, 10},
	}},
	{"Game", []measure{
		{metrics.Query, "Answer to Steam", "Time the game takes to answer the Steam server browser, asked from the VPS. Only a hint: Steam may answer even if the game lags.", duration, 10},
		{metrics.Dropped, "Lost packets", "UDP packets thrown away because the game did not read them in time. The server is at fault, not the players' connection.", perSecond, 10},
		{metrics.Packets, "Packets", "Received and sent by the game.", perSecond, 10},
		{metrics.Traffic, "Traffic", "Received and sent by the game.", bytesRate, 10 << 10},
	}},
	{"Network of the VPS", []measure{
		{metrics.Ping, "Connection to the internet", "Time to connect to a host outside. Peaks or failures point to the network of the hosting provider.", duration, 10},
	}},
}

// Chart is ready to be drawn: X goes from 0 to chartPoints-1, Y from 0 (top) to 100.
type Chart struct {
	Title, Help string
	Now, Max    string
	Failures    int
	Line, Fails string
	Top         string
	From, To    string
	Width       int
	// Labels is a JSON list with the text of each point, read by monitoring.js.
	Labels string
}

type ChartGroup struct {
	Title  string
	Charts []Chart
}

type Core struct {
	Number int
	Load   float64
}

func (c Core) Text() string { return percent(c.Load) }

type Monitoring struct {
	Nav    Nav
	Range  string
	Ranges []Range
	Cores  []Core
	Groups []ChartGroup
}

func known(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

// niceTop rounds up to 1, 2 or 5 times a power of 10.
func niceTop(v float64) float64 {
	power := math.Pow(10, math.Floor(math.Log10(v)))
	for _, factor := range []float64{1, 2, 5} {
		if v <= factor*power {
			return factor * power
		}
	}
	return 10 * power
}

// clock is short, except when the range covers two days.
func clock(t time.Time, length time.Duration) string {
	if length >= 24*time.Hour {
		return t.Format("Mon 15:04")
	}
	return t.Format("15:04")
}

// drawChart keeps the highest value of each step: an average would hide the short peaks that players feel.
func drawChart(m measure, history metrics.History, length time.Duration, now time.Time) Chart {
	step := length / chartPoints
	end := now.Truncate(step).Add(step)
	start := end.Add(-length)
	chart := Chart{Title: m.title, Help: m.help, Width: chartPoints - 1, From: clock(start, length), To: clock(now, length)}

	type point struct {
		value  float64
		thread string
		failed bool
	}
	points := make([]point, chartPoints)
	for i := range points {
		points[i].value = math.NaN()
	}
	highest, highestAt := math.NaN(), time.Time{}
	for _, sample := range history.Samples {
		i := int(sample.Time.Sub(start) / step)
		if sample.Time.Before(start) || i >= chartPoints {
			continue
		}
		value := sample.Values[m.metric]
		if value == metrics.Failed {
			points[i].failed = true
			chart.Failures++
		}
		if !known(value) {
			continue
		}
		if !known(points[i].value) || value > points[i].value {
			points[i].value, points[i].thread = value, sample.ThreadName
		}
		if !known(highest) || value > highest {
			highest, highestAt = value, sample.Time
		}
	}
	if !known(highest) && chart.Failures == 0 {
		return chart
	}

	top := m.top
	if m.metric == metrics.Memory {
		top = history.MemoryTotal
	}
	if known(highest) {
		chart.Max = m.format(highest) + " at " + clock(highestAt, length)
		if highest > top {
			unit := 1.0
			if m.metric == metrics.Swap || m.metric == metrics.Traffic {
				for highest >= unit*1024 {
					unit *= 1024
				}
			}
			top = unit * niceTop(highest/unit)
		}
	}
	chart.Top = m.format(top)

	last := history.Samples[len(history.Samples)-1]
	switch value := last.Values[m.metric]; {
	case value == metrics.Failed:
		chart.Now = "No answer"
	case known(value):
		chart.Now = m.format(value)
		if m.metric == metrics.Thread {
			chart.Now += " " + last.ThreadName
		}
	}

	var line, fails strings.Builder
	labels := make([]string, chartPoints)
	drawing := false
	for i, p := range points {
		at := clock(start.Add(time.Duration(i)*step), length)
		if p.failed {
			fmt.Fprintf(&fails, "M%d 0V100", i)
			labels[i] = at + " · no answer"
		}
		if !known(p.value) {
			drawing = false
			continue
		}
		y := 100 * (1 - p.value/top)
		if drawing {
			fmt.Fprintf(&line, "L%d %.1f", i, y)
		} else {
			// The empty segment shows a point without neighbours.
			fmt.Fprintf(&line, "M%d %.1fh0", i, y)
		}
		drawing = true
		text := m.format(p.value)
		if m.metric == metrics.Thread {
			text += " " + p.thread
		}
		if p.failed {
			text += ", then no answer"
		}
		labels[i] = at + " · " + text
	}
	chart.Line, chart.Fails = line.String(), fails.String()
	encoded, _ := json.Marshal(labels)
	chart.Labels = string(encoded)
	return chart
}

// gauges is empty until the first measure.
func (a *App) gauges() []Gauge {
	history := a.metrics.Since(time.Now().Add(-4 * metrics.Interval))
	if len(history.Samples) == 0 {
		return nil
	}
	var gauges []Gauge
	last := history.Samples[len(history.Samples)-1]
	if cpu := last.Values[metrics.CPU]; known(cpu) {
		gauges = append(gauges, Gauge{"Processor", cpu, percent(cpu)})
	}
	if memory := last.Values[metrics.Memory]; known(memory) && history.MemoryTotal > 0 {
		gauges = append(gauges, Gauge{"Memory", 100 * memory / history.MemoryTotal,
			bytesSize(memory) + " of " + bytesSize(history.MemoryTotal)})
	}
	return gauges
}

// findGame tells the collector where to look.
func (a *App) findGame(ctx context.Context) (metrics.Game, error) {
	snap, err := a.snapshot(ctx)
	if err != nil {
		return metrics.Game{}, err
	}
	active, _ := snap.Active()
	return metrics.Game{PID: active.PID, QueryPort: queryPorts[active.Name]}, nil
}

func (a *App) monitoring(w http.ResponseWriter, r *http.Request) {
	selected := ranges[0]
	for _, candidate := range ranges {
		if candidate.Name == r.URL.Query().Get("range") {
			selected = candidate
		}
	}
	now := time.Now()
	history := a.metrics.Since(now.Add(-selected.Length))
	page := Monitoring{Nav: a.nav("monitoring"), Range: selected.Name, Ranges: ranges}
	for i, load := range history.Cores {
		page.Cores = append(page.Cores, Core{i + 1, load})
	}
	for _, group := range measureGroups {
		charts := ChartGroup{Title: group.title}
		for _, m := range group.measures {
			charts.Charts = append(charts.Charts, drawChart(m, history, selected.Length, now))
		}
		page.Groups = append(page.Groups, charts)
	}
	name := "monitoring"
	if isHTMX(r) {
		name = "charts-update"
	}
	a.render(w, http.StatusOK, name, page)
}
