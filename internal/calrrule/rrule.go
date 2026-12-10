package calrrule

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

type ByDay struct {
	Ordinal int          // 0 = every, +1..+5 = nth from start of month/year, -1..-5 = nth from end
	Weekday time.Weekday // time.Sunday..time.Saturday
}

type Rule struct {
	Freq       string // DAILY | WEEKLY | MONTHLY | YEARLY
	Interval   int
	Count      int
	Until      time.Time // zero if unset
	ByDay      []ByDay
	ByMonthDay []int
	ByMonth    []int
	WeekStart  time.Weekday
}

type Instance struct {
	StartUTC int64
	EndUTC   int64
}

var weekdayMap = map[string]time.Weekday{
	"SU": time.Sunday,
	"MO": time.Monday,
	"TU": time.Tuesday,
	"WE": time.Wednesday,
	"TH": time.Thursday,
	"FR": time.Friday,
	"SA": time.Saturday,
}

// Parse parses an RFC 5545 RRULE string (with or without leading "RRULE:").
func Parse(raw string) (*Rule, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "RRULE:")
	s = strings.TrimPrefix(s, "rrule:")
	if s == "" {
		return nil, errors.New("empty rrule")
	}

	r := &Rule{
		Interval:  1,
		WeekStart: time.Monday,
	}
	parts := strings.Split(s, ";")
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		kv := strings.SplitN(p, "=", 2)
		if len(kv) != 2 {
			return nil, fmt.Errorf("invalid rrule segment %q", p)
		}
		key := strings.ToUpper(strings.TrimSpace(kv[0]))
		val := strings.ToUpper(strings.TrimSpace(kv[1]))
		switch key {
		case "FREQ":
			switch val {
			case "DAILY", "WEEKLY", "MONTHLY", "YEARLY":
				r.Freq = val
			default:
				return nil, fmt.Errorf("unsupported RRULE FREQ %q", val)
			}
		case "INTERVAL":
			n, err := strconv.Atoi(val)
			if err != nil || n < 1 || n > 1000 {
				return nil, fmt.Errorf("invalid RRULE INTERVAL %q", val)
			}
			r.Interval = n
		case "COUNT":
			n, err := strconv.Atoi(val)
			if err != nil || n < 1 || n > 10000 {
				return nil, fmt.Errorf("invalid RRULE COUNT %q", val)
			}
			r.Count = n
		case "UNTIL":
			u, err := parseUntil(val)
			if err != nil {
				return nil, err
			}
			r.Until = u
		case "BYDAY":
			for _, tok := range strings.Split(val, ",") {
				tok = strings.TrimSpace(tok)
				if len(tok) < 2 {
					return nil, fmt.Errorf("invalid RRULE BYDAY %q", tok)
				}
				wdStr := tok[len(tok)-2:]
				wd, ok := weekdayMap[wdStr]
				if !ok {
					return nil, fmt.Errorf("invalid RRULE BYDAY weekday %q", tok)
				}
				ord := 0
				if len(tok) > 2 {
					n, err := strconv.Atoi(tok[:len(tok)-2])
					if err != nil || n == 0 || n < -5 || n > 5 {
						return nil, fmt.Errorf("invalid RRULE BYDAY ordinal %q", tok)
					}
					ord = n
				}
				r.ByDay = append(r.ByDay, ByDay{Ordinal: ord, Weekday: wd})
			}
		case "BYMONTHDAY":
			for _, tok := range strings.Split(val, ",") {
				n, err := strconv.Atoi(strings.TrimSpace(tok))
				if err != nil || n == 0 || n < -31 || n > 31 {
					return nil, fmt.Errorf("invalid RRULE BYMONTHDAY %q", tok)
				}
				r.ByMonthDay = append(r.ByMonthDay, n)
			}
		case "BYMONTH":
			for _, tok := range strings.Split(val, ",") {
				n, err := strconv.Atoi(strings.TrimSpace(tok))
				if err != nil || n < 1 || n > 12 {
					return nil, fmt.Errorf("invalid RRULE BYMONTH %q", tok)
				}
				r.ByMonth = append(r.ByMonth, n)
			}
		case "WKST":
			wd, ok := weekdayMap[val]
			if !ok {
				return nil, fmt.Errorf("invalid RRULE WKST %q", val)
			}
			r.WeekStart = wd
		default:
			// Ignore unrecognized optional RFC 5545 parameters cleanly.
		}
	}
	if r.Freq == "" {
		return nil, errors.New("RRULE missing required FREQ")
	}
	return r, nil
}

func Validate(raw string) error {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	_, err := Parse(raw)
	return err
}

func parseUntil(val string) (time.Time, error) {
	if t, err := time.Parse("20060102T150405Z", val); err == nil {
		return t.UTC(), nil
	}
	if t, err := time.Parse("20060102T150405", val); err == nil {
		return t.UTC(), nil
	}
	if t, err := time.Parse("20060102", val); err == nil {
		return t.UTC().Add(24*time.Hour - time.Second), nil
	}
	return time.Time{}, fmt.Errorf("invalid RRULE UNTIL %q", val)
}

// Expand expands a single or recurring event into concrete UTC instances overlapping [windowStartUTC, windowEndUTC).
// Wall-clock times are anchored in `tzName` so DST transitions keep meetings at the expected local hour.
func Expand(startUTC, endUTC int64, tzName, rruleStr string, exdates []int64, windowStartUTC, windowEndUTC int64) ([]Instance, error) {
	durSec := endUTC - startUTC
	if durSec <= 0 {
		durSec = 1800
	}
	exSet := make(map[int64]bool, len(exdates))
	for _, ex := range exdates {
		exSet[ex] = true
	}

	if strings.TrimSpace(rruleStr) == "" {
		if exSet[startUTC] {
			return nil, nil
		}
		if startUTC < windowEndUTC && endUTC > windowStartUTC {
			return []Instance{{StartUTC: startUTC, EndUTC: endUTC}}, nil
		}
		return nil, nil
	}

	rule, err := Parse(rruleStr)
	if err != nil {
		return nil, err
	}

	loc, err := time.LoadLocation(tzName)
	if err != nil || loc == nil {
		loc = time.UTC
	}

	origin := time.Unix(startUTC, 0).In(loc)
	hour, min, sec := origin.Clock()

	const maxReturned = 500
	const maxIterations = 20000

	var out []Instance
	emittedCount := 0

	consider := func(candLocal time.Time) (stop bool) {
		if candLocal.Before(origin) {
			return false
		}
		candUTC := candLocal.UTC()
		if !rule.Until.IsZero() && candUTC.After(rule.Until) {
			return true
		}
		cStart := candUTC.Unix()
		cEnd := cStart + durSec

		emittedCount++
		if !exSet[cStart] && cStart < windowEndUTC && cEnd > windowStartUTC {
			out = append(out, Instance{StartUTC: cStart, EndUTC: cEnd})
			if len(out) >= maxReturned {
				return true
			}
		}
		if rule.Count > 0 && emittedCount >= rule.Count {
			return true
		}
		if cStart >= windowEndUTC {
			return true
		}
		return false
	}

	switch rule.Freq {
	case "DAILY":
		dayFilter := make(map[time.Weekday]bool, len(rule.ByDay))
		for _, bd := range rule.ByDay {
			dayFilter[bd.Weekday] = true
		}
		monthFilter := makeIntSet(rule.ByMonth)

		// Fast-forward when COUNT is not set and origin is far before windowStart.
		startStep := 0
		if rule.Count == 0 && startUTC+durSec < windowStartUTC {
			daysDiff := int((windowStartUTC - durSec - startUTC) / 86400)
			if daysDiff > rule.Interval*2 {
				startStep = (daysDiff / rule.Interval) - 1
			}
		}
		for i := startStep; i < startStep+maxIterations; i++ {
			d := time.Date(origin.Year(), origin.Month(), origin.Day()+i*rule.Interval, hour, min, sec, 0, loc)
			if len(monthFilter) > 0 && !monthFilter[int(d.Month())] {
				continue
			}
			if len(dayFilter) > 0 && !dayFilter[d.Weekday()] {
				continue
			}
			if consider(d) {
				break
			}
		}

	case "WEEKLY":
		days := make([]time.Weekday, 0, len(rule.ByDay))
		if len(rule.ByDay) == 0 {
			days = append(days, origin.Weekday())
		} else {
			seen := map[time.Weekday]bool{}
			for _, bd := range rule.ByDay {
				if !seen[bd.Weekday] {
					seen[bd.Weekday] = true
					days = append(days, bd.Weekday)
				}
			}
		}
		monthFilter := makeIntSet(rule.ByMonth)
		// Align week base to rule.WeekStart on or before origin.
		offsetToWkst := (int(origin.Weekday()) - int(rule.WeekStart) + 7) % 7
		weekBase := time.Date(origin.Year(), origin.Month(), origin.Day()-offsetToWkst, hour, min, sec, 0, loc)

		// Sort weekdays relative to rule.WeekStart so occurrences emit chronologically.
		sort.Slice(days, func(i, j int) bool {
			return (int(days[i])-int(rule.WeekStart)+7)%7 < (int(days[j])-int(rule.WeekStart)+7)%7
		})

		startWeek := 0
		if rule.Count == 0 && startUTC+durSec < windowStartUTC {
			weeksDiff := int((windowStartUTC - durSec - startUTC) / (7 * 86400))
			if weeksDiff > rule.Interval*2 {
				startWeek = (weeksDiff / rule.Interval) - 1
			}
		}

		done := false
		for w := startWeek; w < startWeek+maxIterations && !done; w++ {
			for _, wd := range days {
				dOff := (int(wd) - int(rule.WeekStart) + 7) % 7
				cand := time.Date(weekBase.Year(), weekBase.Month(), weekBase.Day()+w*rule.Interval*7+dOff, hour, min, sec, 0, loc)
				if len(monthFilter) > 0 && !monthFilter[int(cand.Month())] {
					continue
				}
				if consider(cand) {
					done = true
					break
				}
			}
		}

	case "MONTHLY":
		monthFilter := makeIntSet(rule.ByMonth)
		startIdx := 0
		if rule.Count == 0 && startUTC+durSec < windowStartUTC {
			monthsDiff := int((windowStartUTC - durSec - startUTC) / (31 * 86400))
			if monthsDiff > rule.Interval*2 {
				startIdx = (monthsDiff / rule.Interval) - 1
			}
		}
		done := false
		for mIdx := startIdx; mIdx < startIdx+maxIterations && !done; mIdx++ {
			totalMonths := int(origin.Month()-1) + mIdx*rule.Interval
			y := origin.Year() + totalMonths/12
			m := time.Month(totalMonths%12 + 1)
			if len(monthFilter) > 0 && !monthFilter[int(m)] {
				continue
			}
			for _, dayNum := range monthlyDays(y, m, origin.Day(), rule.ByDay, rule.ByMonthDay) {
				cand := time.Date(y, m, dayNum, hour, min, sec, 0, loc)
				if consider(cand) {
					done = true
					break
				}
			}
		}

	case "YEARLY":
		months := rule.ByMonth
		if len(months) == 0 {
			months = []int{int(origin.Month())}
		}
		sort.Ints(months)
		startIdx := 0
		if rule.Count == 0 && startUTC+durSec < windowStartUTC {
			yearsDiff := int((windowStartUTC - durSec - startUTC) / (366 * 86400))
			if yearsDiff > rule.Interval*2 {
				startIdx = (yearsDiff / rule.Interval) - 1
			}
		}
		done := false
		for yIdx := startIdx; yIdx < startIdx+maxIterations && !done; yIdx++ {
			y := origin.Year() + yIdx*rule.Interval
			for _, mon := range months {
				m := time.Month(mon)
				for _, dayNum := range monthlyDays(y, m, origin.Day(), rule.ByDay, rule.ByMonthDay) {
					cand := time.Date(y, m, dayNum, hour, min, sec, 0, loc)
					if consider(cand) {
						done = true
						break
					}
				}
				if done {
					break
				}
			}
		}
	}

	return out, nil
}

func makeIntSet(vals []int) map[int]bool {
	if len(vals) == 0 {
		return nil
	}
	m := make(map[int]bool, len(vals))
	for _, v := range vals {
		m[v] = true
	}
	return m
}

func daysInMonth(year int, month time.Month) int {
	return time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

func monthlyDays(year int, month time.Month, defaultDay int, byDay []ByDay, byMonthDay []int) []int {
	dim := daysInMonth(year, month)
	seen := map[int]bool{}
	var days []int

	add := func(d int) {
		if d >= 1 && d <= dim && !seen[d] {
			seen[d] = true
			days = append(days, d)
		}
	}

	if len(byDay) > 0 {
		for _, bd := range byDay {
			var matches []int
			for d := 1; d <= dim; d++ {
				if time.Date(year, month, d, 12, 0, 0, 0, time.UTC).Weekday() == bd.Weekday {
					matches = append(matches, d)
				}
			}
			if bd.Ordinal == 0 {
				for _, d := range matches {
					add(d)
				}
			} else if bd.Ordinal > 0 {
				if bd.Ordinal <= len(matches) {
					add(matches[bd.Ordinal-1])
				}
			} else {
				idx := len(matches) + bd.Ordinal
				if idx >= 0 && idx < len(matches) {
					add(matches[idx])
				}
			}
		}
	} else if len(byMonthDay) > 0 {
		for _, md := range byMonthDay {
			if md > 0 {
				add(md)
			} else {
				add(dim + 1 + md)
			}
		}
	} else {
		add(defaultDay)
	}

	sort.Ints(days)
	return days
}
