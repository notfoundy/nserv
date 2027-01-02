// Package metrics measures the machine and the active game, and remembers the last 24 hours.
package metrics

import (
	"context"
	"math"
	"sort"
	"sync"
	"time"
)

const (
	Interval = 5 * time.Second
	Keep     = 24 * time.Hour

	gameInterval = time.Minute
)

// Metric is an index of Sample.Values.
type Metric int

const (
	Thread         Metric = iota // busiest thread, in % of one core
	CPU                          // all cores together, in %
	Core                         // busiest core, in %
	Steal                        // in % of the CPU time
	IOWait                       // in % of the CPU time
	CPUPressure                  // % of the time when something waited for the CPU
	MemoryPressure               // same for the memory
	IOPressure                   // same for the disk
	Memory                       // bytes
	Swap                         // bytes
	Traffic                      // bytes/s of the game, both ways
	Packets                      // packets/s of the game, both ways
	Dropped                      // UDP packets/s that the game did not read in time
	Query                        // answer time of the game, in ms
	Ping                         // connection time to a host on the internet, in ms
	metricCount
)

// Failed is the value of a probe without an answer. An unknown value is NaN.
var Failed = math.Inf(1)

type Sample struct {
	Time   time.Time
	Values [metricCount]float64
	// ThreadName is the program name of the busiest thread.
	ThreadName string
}

func newSample(now time.Time) Sample {
	s := Sample{Time: now}
	for i := range s.Values {
		s.Values[i] = math.NaN()
	}
	return s
}

// Game is the running game. PID is 0 if there is none, QueryPort if it has no Steam query port.
type Game struct {
	PID       int
	QueryPort int
}

// Collector fills the history while Run runs.
type Collector struct {
	// FindGame is slow: it asks the container engine.
	FindGame func(context.Context) (Game, error)
	// PingAddress is host:port, or empty to send nothing.
	PingAddress string

	reader reader

	gameMu sync.Mutex
	game   Game

	mu          sync.Mutex
	samples     []Sample
	cores       []float64
	memoryTotal float64
}

func NewCollector(findGame func(context.Context) (Game, error)) *Collector {
	return &Collector{FindGame: findGame, reader: reader{root: "/proc"}}
}

func (c *Collector) Run(ctx context.Context) {
	go c.followGame(ctx)
	ticker := time.NewTicker(Interval)
	defer ticker.Stop()
	for {
		c.collect(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// followGame is rare and apart: the container engine must neither load the machine nor delay a sample.
func (c *Collector) followGame(ctx context.Context) {
	ticker := time.NewTicker(gameInterval)
	defer ticker.Stop()
	for {
		game, err := c.FindGame(ctx)
		if err == nil {
			c.gameMu.Lock()
			c.game = game
			c.gameMu.Unlock()
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (c *Collector) collect(ctx context.Context) {
	c.gameMu.Lock()
	game := c.game
	c.gameMu.Unlock()

	now := time.Now()
	sample := newSample(now)
	cores, memoryTotal := c.reader.read(&sample, game.PID)

	var probes sync.WaitGroup
	if game.PID != 0 && game.QueryPort != 0 {
		probes.Go(func() { sample.Values[Query] = query(ctx, game.QueryPort) })
	}
	if c.PingAddress != "" {
		probes.Go(func() { sample.Values[Ping] = ping(ctx, c.PingAddress) })
	}
	probes.Wait()
	if ctx.Err() == nil {
		c.Add(sample, cores, memoryTotal)
	}
}

// Add appends a sample, with the load of each core in % and the memory of the machine in bytes.
func (c *Collector) Add(sample Sample, cores []float64, memoryTotal float64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.samples = append(c.samples, sample)
	c.samples = c.samples[c.firstAfter(sample.Time.Add(-Keep)):]
	c.cores, c.memoryTotal = cores, memoryTotal
}

func (c *Collector) firstAfter(t time.Time) int {
	return sort.Search(len(c.samples), func(i int) bool { return !c.samples[i].Time.Before(t) })
}

// History is what was measured since a date. It must not be modified.
type History struct {
	Samples     []Sample
	Cores       []float64
	MemoryTotal float64
}

func (c *Collector) Since(t time.Time) History {
	c.mu.Lock()
	defer c.mu.Unlock()
	return History{Samples: c.samples[c.firstAfter(t):], Cores: c.cores, MemoryTotal: c.memoryTotal}
}
