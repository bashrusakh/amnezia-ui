package web

import "time"

// Clock display helpers. Every rendered clock time names its zone: without
// JavaScript the panel renders in the server's zone (time.Local); clock.js
// rewrites the same elements into the browser zone with the same shapes.
// ISO timestamps stay in datetime/data attributes for that rewrite.

// clockAt formats t in the server zone with an explicit zone label.
func clockAt(t time.Time, layout string) string {
	if t.IsZero() {
		return "—"
	}
	lt := t.In(time.Local)
	return lt.Format(layout) + " (" + lt.Format("MST") + ")"
}

// clockTime is HH:MM:SS with the zone label (freshness/metric timestamps).
func clockTime(t time.Time) string { return clockAt(t, "15:04:05") }

// clockHM is HH:MM with the zone label (strip timestamps).
func clockHM(t time.Time) string { return clockAt(t, "15:04") }

// clockStamp is DD.MM HH:MM with the zone label (event journal, ranges).
func clockStamp(t time.Time) string { return clockAt(t, "02.01 15:04") }

// clockShort is DD.MM HH:MM in the server zone without a zone label: for a
// range whose single trailing label already covers both endpoints.
func clockShort(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return t.In(time.Local).Format("02.01 15:04")
}

// serverZone names the process zone (no parentheses) for labels that cover a
// range of timestamps.
func serverZone() string { return time.Now().In(time.Local).Format("MST") }
