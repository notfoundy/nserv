package main

import (
	"fmt"
	"time"
)

// Backup is an archive of a save.
type Backup struct {
	File  string `json:"file"`
	Bytes int64  `json:"bytes"`
	Time  int64  `json:"time"`
}

func (b Backup) Date() string { return time.Unix(b.Time, 0).Format("2 Jan 2006, 15:04") }
func (b Backup) Size() string { return size(b.Bytes) }

// Save is a playthrough. The ID never changes, the label is the name shown to people.
type Save struct {
	ID      string   `json:"id"`
	Label   string   `json:"label"`
	Active  bool     `json:"active"`
	Backups []Backup `json:"backups"`
}

func size(bytes int64) string {
	switch {
	case bytes >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(bytes)/(1<<30))
	case bytes >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(bytes)/(1<<20))
	case bytes >= 1<<10:
		return fmt.Sprintf("%.0f kB", float64(bytes)/(1<<10))
	}
	return fmt.Sprintf("%d B", bytes)
}
