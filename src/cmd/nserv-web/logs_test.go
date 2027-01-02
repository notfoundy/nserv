package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestParseLogLine(t *testing.T) {
	at := time.Date(2027, 1, 2, 11, 10, 52, 0, time.UTC)
	for _, test := range []struct {
		text string
		want LogLine
	}{
		{"satisfactory-1  | 2027-01-02T11:10:52Z [2027.01.02-11.10.51:732][ 63]LogSave: Warning: Size mismatch!\n",
			LogLine{at, "Save", "warning", "Size mismatch!"}},
		{"\x1b[1;32m[satisfactory] |\x1b[0m 2027-01-02T12:10:52+01:00 LogNet: Podman", LogLine{at, "Net", "", "Podman"}},
		{"2027-01-02T12:10:52+01:00 [2027.01.02-11.10.52:732][663]LogServer: Display: No error",
			LogLine{at, "Server", "", "No error"}},
		{"[2027.01.02-11.10.52:732][663]LogNet: Error: Lost", LogLine{at, "Net", "error", "Lost"}},
		{"game-1 | 2027-01-02T11:10:52Z Update 1%\rUpdate 99%\r\n", LogLine{at, "", "", "Update 99%"}},
		{"game-1 | 2027-01-02T11:10:52Z [ERROR] failed", LogLine{at, "", "error", "[ERROR] failed"}},
		{"game-1 | 2027-01-02T11:10:52Z ", LogLine{Time: at}},
		{"0 errors | nothing known", LogLine{Text: "0 errors | nothing known"}},
		{"  indented", LogLine{Text: "  indented"}},
	} {
		if got := parseLogLine(test.text); got != test.want {
			t.Errorf("%q: got %+v", test.text, got)
		}
	}
}

func TestParseLogs(t *testing.T) {
	logs := parseLogs(strings.Join([]string{
		"s-1  | 2027-01-02T11:10:52Z LogGame: World Serialization (save): 0.201 seconds (game thread)",
		"s-1  | 2027-01-02T11:10:52Z LogGame: Compression: 0.194 seconds (background)",
		"s-1  | 2027-01-02T11:10:52Z LogGame: Write To Disk: 0.002 seconds (background)",
		"s-1  | 2027-01-02T11:11:02Z LogNet: NotifyAcceptingConnection accepted aggregation: [::ffff:192.0.2.1]:49535 (57)",
		"s-1  | 2027-01-02T11:11:03Z LogNet: NotifyAcceptingConnection accepted from: [::ffff:192.0.2.1]:49535",
		"",
		"s-1  | 2027-01-02T11:11:04Z LogNet: NotifyAcceptingConnection accepted from: [::ffff:192.0.2.1]:49535",
		"s-1  | 2027-01-02T11:11:05Z LogNet: Warning: NotifyAcceptingConnection refused",
		"s-1  | 2027-01-02T11:11:06Z Players: 1",
		"s-1  | 2027-01-02T11:11:07Z Players: 2",
		"s-1  | 2027-01-02T11:11:08Z Players: 13",
		"s-1  | 2027-01-02T11:11:09Z same",
		"s-1  | 2027-01-02T11:11:10Z same",
	}, "\n"), nil)
	var got []string
	for _, entry := range logs.Entries {
		got = append(got, strings.Repeat("+", len(entry.Folded))+entry.Text)
	}
	want := []string{
		"World Serialization (save): 0.201 seconds (game thread)",
		"Compression: 0.194 seconds (background)",
		"Write To Disk: 0.002 seconds (background)",
		"+++NotifyAcceptingConnection accepted …",
		"NotifyAcceptingConnection refused",
		"+++Players: …",
		"same",
		"same",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got %q", got)
	}
	if last := logs.Entries[3].Last; last.Second() != 4 {
		t.Errorf("the last time is %s", last)
	}
}

// The entries must be the same whether the lines come at once or one by one.
func TestParseLogsInParts(t *testing.T) {
	lines := []string{
		"2027-01-02T11:00:00Z first",
		"2027-01-02T11:00:00Z value 1", // same time, as with Podman
		"2027-01-02T11:00:00Z value 2",
		"2027-01-02T11:00:01Z value 3",
		"2027-01-02T11:00:01Z value 4",
		"2027-01-02T11:00:01Z other",
		"2027-01-02T11:00:01Z other",
		"2027-01-02T11:00:02Z end",
	}
	show := func(entries []LogEntry) string {
		var text strings.Builder
		for _, entry := range entries {
			fmt.Fprintf(&text, "%d %s\n", len(entry.Folded), entry.Text)
		}
		return text.String()
	}
	logs := parseLogs(lines[0], nil)
	settled := show(logs.Settled())
	for end := 2; end <= len(lines); end++ {
		output := strings.Join(lines[:end], "\n")
		if parseLogs(strings.Join(lines[:end-1], "\n"), logs.Next) != nil {
			t.Errorf("%d: nothing changed", end-1)
		}
		logs = parseLogs(output, logs.Next)
		if logs == nil || logs.Restarted {
			t.Fatalf("%d: got %+v", end, logs)
		}
		settled += show(logs.Settled())
		if got, want := settled+show(logs.Growing()), show(parseLogs(output, nil).Entries); got != want {
			t.Errorf("%d: got %q, want %q", end, got, want)
		}
	}
	if again := parseLogs("2027-01-02T12:00:00Z new start", logs.Next); again == nil || !again.Restarted {
		t.Errorf("got %+v", again)
	}
	if parseLogs("", logs.Next) != nil {
		t.Error("the lines must stay when the game stops")
	}
}
