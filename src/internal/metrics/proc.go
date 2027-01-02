package metrics

import (
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	// Unit of the CPU times in /proc: it is 100 on every architecture that Go supports on Linux.
	ticksPerSecond = 100
	// The threads of calmer processes, in % of a core, are not worth reading.
	busyProcess = 5
)

// reader compares the counters of /proc with the ones of the previous read.
type reader struct {
	root string

	at        time.Time
	cpus      [][]float64
	processes map[string]float64
	threads   map[string]float64
	pressure  map[Metric]float64
	gamePID   int
	network   map[Metric]float64
}

func (r *reader) file(path ...string) string {
	content, _ := os.ReadFile(filepath.Join(append([]string{r.root}, path...)...))
	return string(content)
}

func (r *reader) read(s *Sample, gamePID int) (cores []float64, memoryTotal float64) {
	elapsed := s.Time.Sub(r.at).Seconds()
	r.at = s.Time
	cores = r.readCPU(s)
	memoryTotal = r.readMemory(s)
	r.readPressure(s, elapsed)
	r.readThreads(s, elapsed)
	r.readNetwork(s, elapsed, gamePID)
	return cores, memoryTotal
}

func numbers(fields []string) []float64 {
	values := make([]float64, len(fields))
	for i, field := range fields {
		values[i], _ = strconv.ParseFloat(field, 64)
	}
	return values
}

// readCPU fills the metrics of /proc/stat. The first line is the sum of the cores.
func (r *reader) readCPU(s *Sample) (cores []float64) {
	var cpus [][]float64
	for line := range strings.Lines(r.file("stat")) {
		fields := strings.Fields(line)
		if len(fields) < 9 || !strings.HasPrefix(fields[0], "cpu") {
			break
		}
		// user nice system idle iowait irq softirq steal. The next ones are already in user and nice.
		cpus = append(cpus, numbers(fields[1:9]))
	}
	previous := r.cpus
	r.cpus = cpus
	if len(cpus) == 0 || len(previous) != len(cpus) {
		return nil
	}
	for i := range cpus {
		var delta [8]float64
		var total float64
		for j := range delta {
			// iowait can go backwards.
			delta[j] = max(0, cpus[i][j]-previous[i][j])
			total += delta[j]
		}
		if total == 0 {
			return nil
		}
		used := 100 * (total - delta[3] - delta[4] - delta[7]) / total
		if i > 0 {
			cores = append(cores, used)
			s.Values[Core] = maxKnown(s.Values[Core], used)
			continue
		}
		s.Values[CPU] = used
		s.Values[IOWait] = 100 * delta[4] / total
		s.Values[Steal] = 100 * delta[7] / total
	}
	return cores
}

func maxKnown(a, b float64) float64 {
	if math.IsNaN(a) {
		return b
	}
	return max(a, b)
}

func (r *reader) readMemory(s *Sample) (total float64) {
	values := make(map[string]float64)
	for line := range strings.Lines(r.file("meminfo")) {
		name, rest, _ := strings.Cut(line, ":")
		if fields := strings.Fields(rest); len(fields) > 0 {
			values[name] = numbers(fields[:1])[0] * 1024
		}
	}
	if values["MemTotal"] == 0 {
		return 0
	}
	s.Values[Memory] = values["MemTotal"] - values["MemAvailable"]
	s.Values[Swap] = values["SwapTotal"] - values["SwapFree"]
	return values["MemTotal"]
}

// rate is NaN without a previous value, or if the counter started again from zero.
func rate(before map[Metric]float64, metric Metric, value, elapsed float64) float64 {
	previous, ok := before[metric]
	if !ok || value < previous || elapsed <= 0 {
		return math.NaN()
	}
	return (value - previous) / elapsed
}

// readPressure needs a kernel with PSI, which some hosting providers turn off.
func (r *reader) readPressure(s *Sample, elapsed float64) {
	current := make(map[Metric]float64)
	for metric, name := range map[Metric]string{CPUPressure: "cpu", MemoryPressure: "memory", IOPressure: "io"} {
		line, _, _ := strings.Cut(r.file("pressure", name), "\n")
		_, total, ok := strings.Cut(line, "total=")
		if !ok || !strings.HasPrefix(line, "some ") {
			continue
		}
		microseconds := numbers([]string{total})[0]
		current[metric] = microseconds
		s.Values[metric] = min(100, rate(r.pressure, metric, microseconds, elapsed)/1e6*100)
	}
	r.pressure = current
}

// cpuTime reads a "stat" file of a process or a thread. The name may contain spaces and brackets.
func cpuTime(stat string) (name string, ticks float64, ok bool) {
	start, end := strings.Index(stat, "("), strings.LastIndex(stat, ")")
	if start < 0 || end < start {
		return "", 0, false
	}
	fields := strings.Fields(stat[end+1:])
	if len(fields) < 13 {
		return "", 0, false
	}
	times := numbers(fields[11:13])
	return stat[start+1 : end], times[0] + times[1], true
}

func (r *reader) readThreads(s *Sample, elapsed float64) {
	processes, threads := make(map[string]float64), make(map[string]float64)
	percent := func(ticks float64) float64 { return 100 * ticks / ticksPerSecond / elapsed }
	calm, calmName, busy := math.NaN(), "", false
	pids, _ := filepath.Glob(filepath.Join(r.root, "[0-9]*"))
	for _, path := range pids {
		pid := filepath.Base(path)
		process, ticks, ok := cpuTime(r.file(pid, "stat"))
		if !ok {
			continue
		}
		processes[pid] = ticks
		before, known := r.processes[pid]
		if !known || elapsed <= 0 {
			continue
		}
		if load := max(0, percent(ticks-before)); load < busyProcess {
			if math.IsNaN(calm) || load > calm {
				calm, calmName = load, process
			}
			continue
		}
		busy = true
		tasks, _ := os.ReadDir(filepath.Join(path, "task"))
		for _, task := range tasks {
			name, ticks, ok := cpuTime(r.file(pid, "task", task.Name(), "stat"))
			if !ok {
				continue
			}
			threads[task.Name()] = ticks
			before, known := r.threads[task.Name()]
			if !known {
				continue
			}
			// The times are rounded to 10 ms.
			load := min(100, max(0, percent(ticks-before)))
			if math.IsNaN(s.Values[Thread]) || load > s.Values[Thread] {
				s.Values[Thread], s.ThreadName = load, name
			}
		}
	}
	// On a calm machine, the busiest process is close enough.
	if !busy {
		s.Values[Thread], s.ThreadName = calm, calmName
	}
	r.processes, r.threads = processes, threads
}

// readNetwork reads the counters of the container: any process sees the ones of its own network.
func (r *reader) readNetwork(s *Sample, elapsed float64, pid int) {
	if pid != r.gamePID {
		r.network = nil
	}
	r.gamePID = pid
	current := make(map[Metric]float64)
	if pid != 0 {
		folder := strconv.Itoa(pid)
		for line := range strings.Lines(r.file(folder, "net", "dev")) {
			name, rest, ok := strings.Cut(line, ":")
			fields := strings.Fields(rest)
			if !ok || len(fields) < 10 || strings.TrimSpace(name) == "lo" {
				continue
			}
			values := numbers(fields)
			current[Traffic] += values[0] + values[8]
			current[Packets] += values[1] + values[9]
		}
		if dropped, ok := udpDropped(r.file(folder, "net", "snmp")); ok {
			current[Dropped] = dropped
		}
	}
	for metric, value := range current {
		s.Values[metric] = rate(r.network, metric, value, elapsed)
	}
	r.network = current
}

// udpDropped finds the column by its name, on the first of the two "Udp:" lines.
func udpDropped(snmp string) (float64, bool) {
	var names []string
	for line := range strings.Lines(snmp) {
		fields := strings.Fields(line)
		if len(fields) == 0 || fields[0] != "Udp:" {
			continue
		}
		if names == nil {
			names = fields
			continue
		}
		for i, name := range names {
			if name == "RcvbufErrors" && i < len(fields) {
				return numbers(fields[i : i+1])[0], true
			}
		}
	}
	return 0, false
}
