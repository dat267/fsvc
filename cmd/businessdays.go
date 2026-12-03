// Package cmd is the CLI application package for fsvc.
package cmd

import "time"

// Time-of-day arithmetic the business-day helpers share.
const (
	// minutesPerHour and minutesPerDay convert clock times to days.
	minutesPerHour = 60
	minutesPerDay  = 24 * minutesPerHour
	// quarterHourMinutes is the rounding step for planned dates.
	quarterHourMinutes = 15
)

// NowInTZAt converts t to the given IANA location, returning t unchanged when
// loc is empty or invalid. time.LoadLocation caches locations internally, so
// repeated calls are cheap.
func NowInTZAt(loc string, t time.Time) time.Time {
	if loc == "" {
		return t
	}
	l, err := time.LoadLocation(loc)
	if err != nil {
		return t
	}
	return t.In(l)
}

// AddBusinessDays adds n weekdays, skipping weekends.
func AddBusinessDays(t time.Time, n int) time.Time {
	for i := 0; i < n; {
		t = t.AddDate(0, 0, 1)
		if isWeekday(t) {
			i++
		}
	}
	return t
}

// roundUpQuarterHour rounds t up to the next quarter-hour boundary (:00, :15,
// :30, :45) in t's own location. Times already exactly on a boundary are
// returned unchanged.
func roundUpQuarterHour(t time.Time) time.Time {
	h, m, sec := t.Clock()
	total := h*minutesPerHour + m
	if sec != 0 || total%quarterHourMinutes != 0 {
		total = (total/quarterHourMinutes + 1) * quarterHourMinutes
	}
	// time.Date normalizes overflow (60 minutes, 24 hours) into the next
	// hour/day, which handles rollover cases like 23:59:59 -> 00:00:00.
	return time.Date(t.Year(), t.Month(), t.Day(), total/minutesPerHour, total%minutesPerHour, 0, 0, t.Location())
}

// BusinessDaysBetween returns the number of weekdays between from and to,
// as a float. Weekends are skipped; partial start/end days count
// fractionally.
func BusinessDaysBetween(from, to time.Time) float64 {
	if to.Before(from) {
		from, to = to, from
	}

	loc := to.Location()
	from = from.In(loc)
	start := time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, loc)
	end := time.Date(to.Year(), to.Month(), to.Day(), 0, 0, 0, 0, loc)

	// Whole weekdays on [start, end).
	full := 0.0
	for d := start; d.Before(end); d = d.AddDate(0, 0, 1) {
		if isWeekday(d) {
			full++
		}
	}

	// The start day is partially elapsed; the end day is partially complete.
	fracFrom := 0.0
	if isWeekday(from) {
		fracFrom = from.Sub(start).Minutes() / minutesPerDay
	}
	fracTo := 0.0
	if isWeekday(to) {
		fracTo = to.Sub(end).Minutes() / minutesPerDay
	}
	return full - fracFrom + fracTo
}

func isWeekday(t time.Time) bool {
	return t.Weekday() != time.Saturday && t.Weekday() != time.Sunday
}

// TargetEndDate computes a planned_end_date from a base instant: advance by
// days business days, set the time of day to hour, round up to the quarter
// hour, and clamp to the future when now is supplied. It mirrors the
// PowerShell Update-FSvcPlannedEndDates policy, where the base is the ticket's
// last comment rather than the current time.
func TargetEndDate(base time.Time, days, hour int, now time.Time) time.Time {
	end := AddBusinessDays(base, days)
	if hour >= 0 && hour <= 23 {
		end = time.Date(end.Year(), end.Month(), end.Day(), hour, 0, 0, 0, end.Location())
	}
	end = roundUpQuarterHour(end)

	if now.IsZero() || end.After(now) {
		return end
	}

	// Too late already: land on the target hour today, or the next business
	// day when that hour has passed.
	slot := time.Date(now.Year(), now.Month(), now.Day(), hour, 0, 0, 0, now.Location())
	if !slot.After(now) {
		slot = AddBusinessDays(slot, 1)
	}
	return slot
}

// EndDateNeedsUpdate reports whether plannedEnd differs from target. A missing
// date always needs an update; equal instants in different offsets do not.
func EndDateNeedsUpdate(plannedEnd *time.Time, target time.Time) bool {
	if plannedEnd == nil {
		return true
	}
	return !plannedEnd.Equal(target)
}
