package schedule

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	_ "time/tzdata" // the container image has no time zones
)

// How often a schedule runs.
const (
	Hourly  = "hour"
	Daily   = "day"
	Weekly  = "week"
	Monthly = "month"
)

// Cadence is when a schedule runs, by the clock of one time zone.
type Cadence struct {
	Every string `json:"every"`
	// Time is HH:MM. An hourly schedule uses only the minutes.
	Time string `json:"time"`
	// Days are the days of a weekly schedule, 0 for Sunday.
	Days []int `json:"days,omitempty"`
	// Day is the day of a monthly one. In a shorter month it is the last day.
	Day int `json:"day,omitzero"`
	// Zone is an IANA name such as Asia/Bangkok.
	Zone string `json:"zone"`
}

// Clean checks c and drops what its kind does not use.
func (c Cadence) Clean() (Cadence, error) {
	c.Every, c.Time, c.Zone = strings.TrimSpace(c.Every), strings.TrimSpace(c.Time), strings.TrimSpace(c.Zone)
	at, err := time.Parse("15:04", c.Time)
	if err != nil {
		return Cadence{}, errors.New("time must be HH:MM, such as 09:00")
	}
	c.Time = at.Format("15:04")
	// LoadLocation takes "" for UTC and "Local" for the server's zone. A schedule
	// that says neither would move when the server does.
	if _, err := time.LoadLocation(c.Zone); err != nil || c.Zone == "" || c.Zone == "Local" {
		return Cadence{}, fmt.Errorf("unknown time zone %q: use a name such as Asia/Bangkok", c.Zone)
	}
	switch c.Every {
	case Hourly, Daily:
		c.Days, c.Day = nil, 0
	case Weekly:
		c.Day = 0
		c.Days = slices.Compact(slices.Sorted(slices.Values(c.Days)))
		if len(c.Days) == 0 || c.Days[0] < 0 || c.Days[len(c.Days)-1] > 6 {
			return Cadence{}, errors.New("choose at least one day of the week, 0 for Sunday to 6 for Saturday")
		}
	case Monthly:
		c.Days = nil
		if c.Day < 1 || c.Day > 31 {
			return Cadence{}, errors.New("the day of the month must be 1 to 31")
		}
	default:
		return Cadence{}, errors.New("every must be hour, day, week, or month")
	}
	return c, nil
}

// Next is the first time after after. It is zero for a cadence Clean would refuse.
func (c Cadence) Next(after time.Time) time.Time {
	loc, err := time.LoadLocation(c.Zone)
	at, terr := time.Parse("15:04", c.Time)
	if err != nil || terr != nil {
		return time.Time{}
	}
	if c.Every == Hourly {
		// Minute by minute, since a zone can be off by half an hour.
		t := after.Truncate(time.Minute)
		for range 60 {
			t = t.Add(time.Minute)
			if t.In(loc).Minute() == at.Minute() {
				return t.UTC()
			}
		}
		return time.Time{}
	}
	from := after.In(loc)
	for i := range 366 {
		y, m, d := from.Year(), from.Month(), from.Day()+i
		// time.Date moves a time that a clock change skips to one that exists.
		t := time.Date(y, m, d, at.Hour(), at.Minute(), 0, 0, loc)
		day := time.Date(y, m, d, 12, 0, 0, 0, loc)
		if t.After(after) && c.on(day) {
			return t.UTC()
		}
	}
	return time.Time{}
}

func (c Cadence) on(day time.Time) bool {
	switch c.Every {
	case Daily:
		return true
	case Weekly:
		return slices.Contains(c.Days, int(day.Weekday()))
	case Monthly:
		last := time.Date(day.Year(), day.Month()+1, 0, 12, 0, 0, 0, day.Location()).Day()
		return day.Day() == min(c.Day, last)
	default:
		return false
	}
}

// String says it in words, without the zone.
func (c Cadence) String() string {
	switch c.Every {
	case Hourly:
		return "every hour at :" + c.Time[max(0, len(c.Time)-2):]
	case Daily:
		return "every day at " + c.Time
	case Weekly:
		if slices.Equal(c.Days, []int{1, 2, 3, 4, 5}) {
			return "every weekday at " + c.Time
		}
		names := make([]string, len(c.Days))
		for i, d := range c.Days {
			names[i] = time.Weekday(d).String()
		}
		list := names[0]
		if n := len(names); n > 1 {
			list = strings.Join(names[:n-1], ", ") + " and " + names[n-1]
		}
		return "every " + list + " at " + c.Time
	case Monthly:
		return fmt.Sprintf("on day %d of every month at %s", c.Day, c.Time)
	default:
		return ""
	}
}
