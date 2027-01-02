package main

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"nserv/internal/nserv"
)

// Fewer similar lines in a row stay as they are.
const minFold = 3

// Logs are all the lines that the engine kept, or only those after a position.
type Logs struct {
	Entries []LogEntry
	// Next is where the next refresh starts: at the last similar lines, which more may join. Nil without a time.
	Next    *LogPosition
	growing int // entries from there
	// Restarted is true if the lines at the asked position are gone: the browser must keep the ones it has.
	Restarted bool
}

// LogPosition is the start of the last similar lines.
type LogPosition struct {
	Since time.Time
	Skip  int // lines before it with the same time: Podman gives one time to all the lines it reads at once
	Count int // lines from there
}

// Settled are the entries that cannot change any more.
func (l *Logs) Settled() []LogEntry { return l.Entries[:len(l.Entries)-l.growing] }

func (l *Logs) Growing() []LogEntry { return l.Entries[len(l.Entries)-l.growing:] }

// LogEntry is a line, or several similar ones folded together.
type LogEntry struct {
	LogLine
	Folded []LogLine
	Last   time.Time
}

type LogLine struct {
	Time     time.Time // zero if it is unknown
	Category string    // from Unreal Engine, without "Log"
	Level    string    // "error", "warning" or nothing
	Text     string
}

var (
	// The name of the container is only there with Docker Compose.
	engineTime = regexp.MustCompile(`^(?:\S+\s+\| ?)?(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\S*) ?`)
	// The time in UTC, then the number of the frame.
	unrealTime     = regexp.MustCompile(`^\[(\d{4}\.\d\d\.\d\d-\d\d\.\d\d\.\d\d):\d{3}\]\[ *\d+\]`)
	unrealCategory = regexp.MustCompile(`^Log(\w+): (?:(Fatal|Error|Warning|Display|Log|Verbose|VeryVerbose): )?`)

	errorWords   = regexp.MustCompile(`(?i)\b(?:error|fatal|critical|exception|panic)\b`)
	warningWords = regexp.MustCompile(`(?i)\b(?:warning|warn)\b`)
	digits       = regexp.MustCompile(`\d+`)
	letter       = regexp.MustCompile(`\pL`)
)

// logPosition reads the position that a refresh starts from, nil for all the logs.
func logPosition(query url.Values) *LogPosition {
	since, err := time.Parse(time.RFC3339Nano, query.Get("since"))
	if err != nil {
		return nil
	}
	skip, _ := strconv.Atoi(query.Get("skip"))
	count, _ := strconv.Atoi(query.Get("count"))
	return &LogPosition{since, skip, count}
}

// parseLogs reads the output of "nserv logs --timestamps". It returns nil if nothing changed since from.
func parseLogs(output string, from *LogPosition) *Logs {
	var lines []LogLine
	for text := range strings.Lines(output) {
		line := parseLogLine(text)
		if line.Text != "" && (from == nil || !line.Time.Before(from.Since)) {
			lines = append(lines, line)
		}
	}
	logs := &Logs{}
	first := 0
	if from != nil {
		for first < min(from.Skip, len(lines)) && lines[first].Time.Equal(from.Since) {
			first++
		}
		logs.Restarted = first == len(lines) || !lines[first].Time.Equal(from.Since)
		if first == len(lines) || !logs.Restarted && len(lines)-first == from.Count {
			return nil
		}
	}

	last, settled := first, 0
	for start := first; start < len(lines); {
		end := start + 1
		if key := lines[start].foldKey(); key != "" {
			for end < len(lines) && lines[end].foldKey() == key {
				end++
			}
		}
		last, settled = start, len(logs.Entries)
		if similar := lines[start:end]; len(similar) >= minFold {
			entry := LogEntry{LogLine: similar[0], Folded: similar, Last: similar[len(similar)-1].Time}
			entry.Text = commonText(similar)
			logs.Entries = append(logs.Entries, entry)
		} else {
			for _, line := range similar {
				logs.Entries = append(logs.Entries, LogEntry{LogLine: line})
			}
		}
		start = end
	}
	logs.growing = len(logs.Entries)
	if len(lines) > 0 && !lines[last].Time.IsZero() {
		next := &LogPosition{Since: lines[last].Time, Count: len(lines) - last}
		for i := last - 1; i >= 0 && lines[i].Time.Equal(next.Since); i-- {
			next.Skip++
		}
		logs.Next = next
		logs.growing -= settled
	}
	return logs
}

func parseLogLine(text string) LogLine {
	var line LogLine
	text = strings.TrimRight(nserv.StripANSI(text), "\r\n")
	if match := engineTime.FindStringSubmatch(text); match != nil {
		if at, err := time.Parse(time.RFC3339Nano, match[1]); err == nil {
			line.Time = at.UTC()
			text = text[len(match[0]):]
		}
	}
	// Only the last state of a progress bar.
	text = text[strings.LastIndex(text, "\r")+1:]
	if match := unrealTime.FindStringSubmatch(text); match != nil {
		if at, err := time.Parse("2006.01.02-15.04.05", match[1]); err == nil && line.Time.IsZero() {
			line.Time = at
		}
		text = text[len(match[0]):]
	}

	severity := ""
	if match := unrealCategory.FindStringSubmatch(text); match != nil {
		line.Category, severity = match[1], match[2]
		text = text[len(match[0]):]
	}
	line.Text = strings.TrimRight(text, " \t")
	switch {
	case severity == "Fatal", severity == "Error":
		line.Level = "error"
	case severity == "Warning":
		line.Level = "warning"
	case severity != "":
	case errorWords.MatchString(text):
		line.Level = "error"
	case warningWords.MatchString(text):
		line.Level = "warning"
	}
	return line
}

// foldKey is the same for the lines to fold together, and empty for those that always stay visible.
func (l LogLine) foldKey() string {
	if l.Level != "" {
		return ""
	}
	if l.Category != "" {
		if word, _, _ := strings.Cut(strings.TrimSpace(l.Text), " "); letter.MatchString(word) {
			return l.Category + ":" + digits.ReplaceAllString(word, "0")
		}
	}
	return l.Category + "::" + digits.ReplaceAllString(l.Text, "0")
}

// commonText is the words that all the lines start with.
func commonText(lines []LogLine) string {
	common := strings.Split(lines[0].Text, " ")
	whole := true
	for _, line := range lines[1:] {
		words := strings.Split(line.Text, " ")
		count := 0
		for count < min(len(common), len(words)) && common[count] == words[count] {
			count++
		}
		whole = whole && count == len(common) && count == len(words)
		common = common[:count]
	}
	text := strings.TrimSpace(strings.Join(common, " "))
	switch {
	case whole:
		return text
	case text == "":
		return lines[0].Text + " …"
	}
	return text + " …"
}
