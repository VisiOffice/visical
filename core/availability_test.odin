#+build !freestanding
package availability

import "core:testing"

@(test)
test_civil_date_roundtrip :: proc(t: ^testing.T) {
	// 1970-01-01 = day 0, Thursday (4)
	testing.expect_value(t, days_from_civil(1970, 1, 1), i64(0))
	testing.expect_value(t, weekday_from_days(0), i32(4))

	// 2026-12-09 = Wednesday (3)
	d := days_from_civil(2026, 12, 9)
	y, m, day := civil_from_days(d)
	testing.expect_value(t, y, i64(2026))
	testing.expect_value(t, m, i64(12))
	testing.expect_value(t, day, i64(9))
	testing.expect_value(t, weekday_from_days(d), i32(3))
	testing.expect_value(t, ymd_from_days(d), i32(20261209))
}

@(test)
test_basic_weekly_slots_and_busy :: proc(t: ^testing.T) {
	// Wednesday 2026-12-09 in UTC (offset 0), 09:00-11:00, 30m slots, busy 09:30-10:00.
	day := days_from_civil(2026, 12, 9)
	day_start := day * SECONDS_PER_DAY
	day_end := (day + 1) * SECONDS_PER_DAY

	weekly := []Weekly_Window{
		{weekday = 3, start_min = 9 * 60, end_min = 11 * 60},
	}
	busy := []Interval{
		{start_utc = day_start + 9 * 3600 + 30 * 60, end_utc = day_start + 10 * 3600},
	}

	req := Request{
		range_start_utc    = day_start,
		range_end_utc      = day_end,
		now_utc            = day_start,
		initial_offset_sec = 0,
		duration_min       = 30,
		step_min           = 30,
		weekly             = weekly,
		busy               = busy,
	}

	out: [32]Interval
	count, status := compute_slots(&req, out[:])
	testing.expect_value(t, status, STATUS_OK)
	testing.expect_value(t, count, 3) // 09:00, 10:00, 10:30
	testing.expect_value(t, out[0].start_utc, day_start + 9 * 3600)
	testing.expect_value(t, out[1].start_utc, day_start + 10 * 3600)
	testing.expect_value(t, out[2].start_utc, day_start + 10 * 3600 + 30 * 60)
}

@(test)
test_buffers_notice_and_daily_cap :: proc(t: ^testing.T) {
	day := days_from_civil(2026, 12, 9) // Wed
	day_start := day * SECONDS_PER_DAY
	day_end := (day + 1) * SECONDS_PER_DAY

	weekly := []Weekly_Window{
		{weekday = 3, start_min = 9 * 60, end_min = 12 * 60},
	}
	// Busy 10:00-10:30. With buffer_before=15m and buffer_after=15m,
	// 09:00-09:30 OK (after buffer ends 09:45 <= 10:00)
	// 09:30-10:00 BLOCKED (after buffer 10:00-10:15 overlaps 10:00-10:30)
	// 10:30-11:00 BLOCKED (before buffer 10:15-10:30 overlaps 10:00-10:30)
	// 11:00-11:30 OK (before buffer 10:45-11:00 >= 10:30)
	// 11:30-12:00 OK
	busy := []Interval{
		{start_utc = day_start + 10 * 3600, end_utc = day_start + 10 * 3600 + 30 * 60},
	}

	req := Request{
		range_start_utc    = day_start,
		range_end_utc      = day_end,
		now_utc            = day_start + 8 * 3600 + 30 * 60, // 08:30
		initial_offset_sec = 0,
		duration_min       = 30,
		step_min           = 30,
		buffer_before_min  = 15,
		buffer_after_min   = 15,
		min_notice_min     = 60, // earliest start 09:30 -> knocks out 09:00 too!
		weekly             = weekly,
		busy               = busy,
	}

	out: [32]Interval
	count, status := compute_slots(&req, out[:])
	testing.expect_value(t, status, STATUS_OK)
	testing.expect_value(t, count, 2) // 11:00 and 11:30
	testing.expect_value(t, out[0].start_utc, day_start + 11 * 3600)
	testing.expect_value(t, out[1].start_utc, day_start + 11 * 3600 + 30 * 60)

	// Now enforce max_bookings_per_day = 1 with 1 existing booking on that day -> 0 slots.
	req.max_bookings_per_day = 1
	req.existing_bookings = busy
	count2, status2 := compute_slots(&req, out[:])
	testing.expect_value(t, status2, STATUS_OK)
	testing.expect_value(t, count2, 0)
}

@(test)
test_date_overrides :: proc(t: ^testing.T) {
	day := days_from_civil(2026, 12, 9) // Wed
	day_start := day * SECONDS_PER_DAY
	day_end := (day + 2) * SECONDS_PER_DAY // Wed + Thu

	weekly := []Weekly_Window{
		{weekday = 3, start_min = 9 * 60, end_min = 10 * 60},
		{weekday = 4, start_min = 9 * 60, end_min = 10 * 60},
	}
	extra := []Minute_Range{{start_min = 14 * 60, end_min = 15 * 60}}
	overrides := []Date_Override{
		{date_ymd = 20261209, unavailable = true},          // Wed off
		{date_ymd = 20261210, unavailable = false, windows = extra}, // Thu moved to 14:00-15:00
	}

	req := Request{
		range_start_utc    = day_start,
		range_end_utc      = day_end,
		now_utc            = day_start,
		initial_offset_sec = 0,
		duration_min       = 30,
		weekly             = weekly,
		overrides          = overrides,
	}

	out: [32]Interval
	count, status := compute_slots(&req, out[:])
	testing.expect_value(t, status, STATUS_OK)
	testing.expect_value(t, count, 2)
	thu_start := (day + 1) * SECONDS_PER_DAY
	testing.expect_value(t, out[0].start_utc, thu_start + 14 * 3600)
	testing.expect_value(t, out[1].start_utc, thu_start + 14 * 3600 + 30 * 60)
}

@(test)
test_dst_spring_forward_america_chicago :: proc(t: ^testing.T) {
	// America/Chicago spring-forward: 2026-03-08 02:00 CST (-6h) -> 03:00 CDT (-5h).
	// Transition instant in UTC: 2026-03-08 08:00:00Z.
	sat := days_from_civil(2026, 3, 7)
	sun := days_from_civil(2026, 3, 8)
	trans_utc := sun * SECONDS_PER_DAY + 8 * 3600

	transitions := []TZ_Transition{
		{at_utc = trans_utc, offset_sec = -5 * 3600},
	}
	weekly := []Weekly_Window{
		{weekday = 6, start_min = 9 * 60, end_min = 10 * 60}, // Sat 09:00 CST = 15:00Z
		{weekday = 0, start_min = 9 * 60, end_min = 10 * 60}, // Sun 09:00 CDT = 14:00Z
	}

	req := Request{
		range_start_utc    = sat * SECONDS_PER_DAY,
		range_end_utc      = (sun + 2) * SECONDS_PER_DAY,
		now_utc            = sat * SECONDS_PER_DAY,
		initial_offset_sec = -6 * 3600,
		duration_min       = 60,
		transitions        = transitions,
		weekly             = weekly,
	}

	out: [16]Interval
	count, status := compute_slots(&req, out[:])
	testing.expect_value(t, status, STATUS_OK)
	testing.expect_value(t, count, 2)
	// Sat 09:00 CST (-6h) == Sat 15:00 UTC
	testing.expect_value(t, out[0].start_utc, sat * SECONDS_PER_DAY + 15 * 3600)
	// Sun 09:00 CDT (-5h) == Sun 14:00 UTC
	testing.expect_value(t, out[1].start_utc, sun * SECONDS_PER_DAY + 14 * 3600)
}

@(test)
test_dst_fall_back_america_chicago :: proc(t: ^testing.T) {
	// America/Chicago fall-back: 2026-11-01 02:00 CDT (-5h) -> 01:00 CST (-6h).
	// Transition instant in UTC: 2026-11-01 07:00:00Z.
	sat := days_from_civil(2026, 10, 31)
	sun := days_from_civil(2026, 11, 1)
	trans_utc := sun * SECONDS_PER_DAY + 7 * 3600

	transitions := []TZ_Transition{
		{at_utc = trans_utc, offset_sec = -6 * 3600},
	}
	weekly := []Weekly_Window{
		{weekday = 6, start_min = 9 * 60, end_min = 10 * 60}, // Sat 09:00 CDT = 14:00Z
		{weekday = 0, start_min = 9 * 60, end_min = 10 * 60}, // Sun 09:00 CST = 15:00Z
	}

	req := Request{
		range_start_utc    = sat * SECONDS_PER_DAY,
		range_end_utc      = (sun + 2) * SECONDS_PER_DAY,
		now_utc            = sat * SECONDS_PER_DAY,
		initial_offset_sec = -5 * 3600,
		duration_min       = 60,
		transitions        = transitions,
		weekly             = weekly,
	}

	out: [16]Interval
	count, status := compute_slots(&req, out[:])
	testing.expect_value(t, status, STATUS_OK)
	testing.expect_value(t, count, 2)
	testing.expect_value(t, out[0].start_utc, sat * SECONDS_PER_DAY + 14 * 3600)
	testing.expect_value(t, out[1].start_utc, sun * SECONDS_PER_DAY + 15 * 3600)
}

@(test)
test_wire_roundtrip :: proc(t: ^testing.T) {
	day := days_from_civil(2026, 12, 9)
	day_start := day * SECONDS_PER_DAY
	day_end := (day + 1) * SECONDS_PER_DAY

	in_buf: [512]u8
	w := Binary_Writer{data = in_buf[:], pos = 0}
	write_u32(&w, MAGIC)
	write_u32(&w, WIRE_VERSION)
	write_i64(&w, day_start)
	write_i64(&w, day_end)
	write_i64(&w, day_start)
	write_u32(&w, 0) // offset 0
	write_u32(&w, 30) // duration 30m
	write_u32(&w, 30) // step 30m
	write_u32(&w, 0) // buf before
	write_u32(&w, 0) // buf after
	write_u32(&w, 0) // min notice
	write_u32(&w, 0) // max advance
	write_u32(&w, 0) // max bookings/day
	write_u32(&w, 0) // 0 transitions
	write_u32(&w, 1) // 1 weekly window
	write_u32(&w, 0) // 0 overrides
	write_u32(&w, 0) // 0 busy
	write_u32(&w, 0) // 0 existing bookings
	// weekly[0]: Wed 09:00-10:00
	write_u32(&w, 3)
	write_u32(&w, 9 * 60)
	write_u32(&w, 10 * 60)

	out_buf: [512]u8
	scratch := new(Scratch)
	defer free(scratch)

	written := compute_slots_wire(in_buf[:w.pos], out_buf[:], scratch)
	testing.expect(t, written > 0)

	r := Binary_Reader{data = out_buf[:written], pos = 0}
	magic, _ := read_u32(&r)
	ver, _ := read_u32(&r)
	status, _ := read_u32(&r)
	num_slots, _ := read_u32(&r)
	testing.expect_value(t, magic, MAGIC)
	testing.expect_value(t, ver, WIRE_VERSION)
	testing.expect_value(t, status, STATUS_OK)
	testing.expect_value(t, num_slots, u32(2))

	s0, _ := read_i64(&r)
	e0, _ := read_i64(&r)
	testing.expect_value(t, s0, day_start + 9 * 3600)
	testing.expect_value(t, e0, day_start + 9 * 3600 + 30 * 60)
}
