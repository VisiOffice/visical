package core

import (
	"time"
	_ "time/tzdata"
)

// TZTransition represents a DST offset change in the host timezone.
type TZTransition struct {
	AtUTC     int64
	OffsetSec int32
}

// ExtractTransitions returns the host timezone's initial UTC offset just before
// rangeStart (padded by 48h to cover local-day boundary rounding in the core)
// and all UTC offset transitions up through rangeEnd + 48h.
func ExtractTransitions(loc *time.Location, rangeStart, rangeEnd time.Time) (int32, []TZTransition) {
	if loc == nil {
		loc = time.UTC
	}
	padStart := rangeStart.UTC().Add(-48 * time.Hour).In(loc)
	padEnd := rangeEnd.UTC().Add(48 * time.Hour)

	_, initOff := padStart.Zone()
	cur := padStart

	var transitions []TZTransition
	for len(transitions) < 64 {
		_, end := cur.ZoneBounds()
		if end.IsZero() || end.After(padEnd) {
			break
		}
		next := end.In(loc)
		_, nextOff := next.Zone()
		transitions = append(transitions, TZTransition{
			AtUTC:     end.Unix(),
			OffsetSec: int32(nextOff),
		})
		cur = next
	}
	return int32(initOff), transitions
}
