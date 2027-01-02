package metrics

import (
	"context"
	"math"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func write(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func stat(name, ticks string) string {
	return "42 (" + name + ") S 1 1 1 0 -1 0 0 0 0 0 " + ticks + " 0 0 20 0 1 0 0 0 0\n"
}

const (
	device = "Inter-| Receive | Transmit\n face |bytes packets\n" +
		"    lo: 900 900 0 0 0 0 0 0 900 900 0 0 0 0 0 0\n"
	udp = "Udp: InDatagrams NoPorts InErrors OutDatagrams RcvbufErrors\nUdp: 0 0 0 0 "
)

func TestReader(t *testing.T) {
	root := t.TempDir()
	r := reader{root: root}
	start := time.Now()

	write(t, root, map[string]string{
		"stat":            "cpu  0 0 0 0 0 0 0 0 0 0\ncpu0 0 0 0 0 0 0 0 0 0 0\ncpu1 0 0 0 0 0 0 0 0 0 0\nintr 1\n",
		"meminfo":         "MemTotal: 8000 kB\nMemFree: 1 kB\nMemAvailable: 3000 kB\nSwapTotal: 100 kB\nSwapFree: 60 kB\n",
		"pressure/cpu":    "some avg10=0.00 avg60=0.00 avg300=0.00 total=1000000\nfull avg10=0.00 total=0\n",
		"42/stat":         stat("game", "0 0"),
		"42/task/42/stat": stat("game", "0 0"),
		"42/task/43/stat": stat("main (1) loop", "0 0"),
		"42/net/dev":      device + "  eth0: 1000 10 0 0 0 0 0 0 1000 10 0 0 0 0 0 0\n",
		"42/net/snmp":     udp + "5\n",
	})
	first := newSample(start)
	r.read(&first, 42)
	for metric, value := range first.Values {
		known := Metric(metric) == Memory || Metric(metric) == Swap
		if math.IsNaN(value) == known {
			t.Errorf("first read: metric %d is %v", metric, value)
		}
	}

	// The threads of a process are only read once it is busy.
	write(t, root, map[string]string{"42/stat": stat("game", "300 100")})
	second := newSample(start.Add(5 * time.Second))
	r.read(&second, 42)

	write(t, root, map[string]string{
		"stat":            "cpu  500 0 110 250 40 0 0 100 0 0\ncpu0 490 0 10 0 0 0 0 0 0 0\ncpu1 10 0 100 250 40 0 0 100 0 0\nintr 1\n",
		"pressure/cpu":    "some avg10=0.00 avg60=0.00 avg300=0.00 total=3500000\nfull avg10=0.00 total=0\n",
		"42/stat":         stat("game", "700 300"),
		"42/task/42/stat": stat("game", "100 0"),
		"42/task/43/stat": stat("main (1) loop", "400 75"),
		"42/net/dev":      device + "  eth0: 6000 60 0 0 0 0 0 0 11000 110 0 0 0 0 0 0\n",
		"42/net/snmp":     udp + "15\n",
	})
	third := newSample(start.Add(10 * time.Second))
	cores, total := r.read(&third, 42)

	if len(cores) != 2 || cores[0] != 100 || cores[1] != 22 || total != 8000*1024 {
		t.Errorf("got the cores %v and %v bytes of memory", cores, total)
	}
	if third.ThreadName != "main (1) loop" {
		t.Errorf("got the thread %q", third.ThreadName)
	}
	for metric, want := range map[Metric]float64{
		Thread: 95, CPU: 61, Core: 100, Steal: 10, IOWait: 4, CPUPressure: 50, MemoryPressure: math.NaN(),
		Memory: 5000 * 1024, Swap: 40 * 1024, Traffic: 3000, Packets: 30, Dropped: 2,
	} {
		if got := third.Values[metric]; math.Abs(got-want) > 0.01 || math.IsNaN(got) != math.IsNaN(want) {
			t.Errorf("metric %d: got %v, want %v", metric, got, want)
		}
	}

	// Nothing moved since: the thread is the calm process itself.
	calm := newSample(start.Add(12 * time.Second))
	r.read(&calm, 42)
	if calm.Values[Thread] != 0 || calm.ThreadName != "game" {
		t.Errorf("got %v for %q", calm.Values[Thread], calm.ThreadName)
	}

	// Another container: its counters have nothing to do with the previous ones.
	write(t, root, map[string]string{"50/net/dev": device + "  eth0: 9000 90 0 0 0 0 0 0 20000 200 0 0 0 0 0 0\n"})
	fourth := newSample(start.Add(15 * time.Second))
	r.read(&fourth, 50)
	if !math.IsNaN(fourth.Values[Traffic]) {
		t.Errorf("got %v", fourth.Values[Traffic])
	}
}

func TestHistory(t *testing.T) {
	c := NewCollector(nil)
	start := time.Now()
	for hour := range 30 {
		c.Add(newSample(start.Add(time.Duration(hour)*time.Hour)), nil, 0)
	}
	if got := len(c.Since(time.Time{}).Samples); got != 25 {
		t.Errorf("kept %d samples", got)
	}
	if got := len(c.Since(start.Add(28 * time.Hour)).Samples); got != 2 {
		t.Errorf("got %d recent samples", got)
	}
}

func TestQuery(t *testing.T) {
	server, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := server.LocalAddr().(*net.UDPAddr).Port
	var info atomic.Value
	info.Store("\x11name\x00map\x00folder\x00game\x00\x01\x02\x03\x10\x00dw")
	go func() {
		request := make([]byte, 100)
		for {
			n, client, err := server.ReadFrom(request)
			if err != nil {
				return
			}
			answer := "\xff\xff\xff\xffA1234"
			if string(request[:n]) == string(queryRequest)+"1234" {
				answer = "\xff\xff\xff\xffI" + info.Load().(string)
			}
			server.WriteTo([]byte(answer), client)
		}
	}()
	if got := query(context.Background(), port); got == Failed || got <= 0 {
		t.Errorf("got %v", got)
	}
	if players, limit, err := SteamPlayers(context.Background(), port); players != 3 || limit != 16 || err != nil {
		t.Errorf("got %d of %d players, %v", players, limit, err)
	}
	for _, truncated := range []string{"", "\x11name\x00map", "\x11name\x00map\x00folder\x00game\x00\x01\x02\x03"} {
		info.Store(truncated)
		if _, _, err := SteamPlayers(context.Background(), port); err == nil {
			t.Errorf("accepted %q", truncated)
		}
	}
	server.Close()
	if got := query(context.Background(), port); got != Failed {
		t.Errorf("got %v from a closed port", got)
	}
}

func TestPing(t *testing.T) {
	server, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if got := ping(context.Background(), server.Addr().String()); got == Failed {
		t.Error("the connection failed")
	}
	server.Close()
	if got := ping(context.Background(), server.Addr().String()); got != Failed {
		t.Errorf("got %v from a closed port", got)
	}
}
