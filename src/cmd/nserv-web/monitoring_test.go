package main

import (
	"math"
	"strings"
	"testing"
	"time"

	"nserv/internal/metrics"
)

func sampleAt(at time.Time, metric metrics.Metric, value float64) metrics.Sample {
	sample := metrics.Sample{Time: at, ThreadName: "<b>game"}
	for i := range sample.Values {
		sample.Values[i] = math.NaN()
	}
	sample.Values[metric] = value
	return sample
}

func TestDrawChart(t *testing.T) {
	now := time.Date(2027, 1, 2, 21, 0, 5, 0, time.Local)
	// Two values in the same step of 10 s, a hole, a failure, then a value.
	history := metrics.History{Samples: []metrics.Sample{
		sampleAt(now.Add(-65*time.Second), metrics.Ping, 40),
		sampleAt(now.Add(-61*time.Second), metrics.Ping, 5),
		sampleAt(now.Add(-20*time.Second), metrics.Ping, metrics.Failed),
		sampleAt(now, metrics.Ping, 25),
	}}
	m := measure{metrics.Ping, "Ping", "", duration, 10}
	chart := drawChart(m, history, 15*time.Minute, now)
	if chart.Line != "M83 20.0h0M89 50.0h0" || chart.Fails != "M87 0V100" {
		t.Errorf("got the line %q and the failures %q", chart.Line, chart.Fails)
	}
	if chart.Now != "25 ms" || chart.Max != "40 ms at 20:59" || chart.Top != "50 ms" || chart.Failures != 1 {
		t.Errorf("got %+v", chart)
	}
	if empty := drawChart(m, metrics.History{}, time.Hour, now); empty.Labels != "" {
		t.Errorf("got %+v", empty)
	}
}

func TestMonitoring(t *testing.T) {
	s := newSite(t)
	s.app.metrics.Add(sampleAt(time.Now(), metrics.Thread, 97), []float64{97, 12}, 8<<30)
	_, body := s.do("GET", "/monitoring?range=1h", nil, map[string]string{"HX-Request": "true"})
	for _, want := range []string{"97% &lt;b&gt;game", "Core 2", "range=1h"} {
		if !strings.Contains(body, want) {
			t.Errorf("%q is missing from %s", want, body)
		}
	}
	if strings.Contains(body, "<html") {
		t.Error("got the whole page")
	}
}
