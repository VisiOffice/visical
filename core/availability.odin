package availability

MAGIC :: u32(0x5643414C) // "VCAL"
WIRE_VERSION :: u32(1)

STATUS_OK :: u32(0)
STATUS_INVALID_INPUT :: u32(1)
STATUS_OUTPUT_TOO_SMALL :: u32(2)

SECONDS_PER_MIN :: i64(60)
SECONDS_PER_DAY :: i64(86400)

TZ_Transition :: struct {
	at_utc:     i64,
	offset_sec: i32,
}

Weekly_Window :: struct {
	weekday:   i32, // 0 = Sunday .. 6 = Saturday
	start_min: i32, // 0..1440
	end_min:   i32, // 0..1440
}

Minute_Range :: struct {
	start_min: i32,
	end_min:   i32,
}

Date_Override :: struct {
	date_ymd:    i32, // YYYYMMDD
	unavailable: bool,
	windows:     []Minute_Range,
}

Interval :: struct {
	start_utc: i64,
	end_utc:   i64,
}

Request :: struct {
	range_start_utc:      i64,
	range_end_utc:        i64,
	now_utc:              i64,
	initial_offset_sec:   i32,
	duration_min:         i32,
	step_min:             i32,
	buffer_before_min:    i32,
	buffer_after_min:     i32,
	min_notice_min:       i32,
	max_advance_days:     i32,
	max_bookings_per_day: i32,
	transitions:          []TZ_Transition,
	weekly:               []Weekly_Window,
	overrides:            []Date_Override,
	busy:                 []Interval,
	existing_bookings:    []Interval,
}

// Civil calendar math (Howard Hinnant's algorithm, proleptic Gregorian).
// days_from_civil returns days since 1970-01-01 (can be negative).
days_from_civil :: proc(y: i64, m: i64, d: i64) -> i64 {
	yr := y - (1 if m <= 2 else 0)
	era := (yr if yr >= 0 else yr - 399) / 400
	yoe := yr - era * 400 // [0, 399]
	doy := (153 * (m + (-3 if m > 2 else 9)) + 2) / 5 + d - 1 // [0, 365]
	doe := yoe * 365 + yoe / 4 - yoe / 100 + doy // [0, 146096]
	return era * 146097 + doe - 719468
}

civil_from_days :: proc(z: i64) -> (y: i64, m: i64, d: i64) {
	zz := z + 719468
	era := (zz if zz >= 0 else zz - 146096) / 146097
	doe := zz - era * 146097 // [0, 146096]
	yoe := (doe - doe / 1460 + doe / 36524 - doe / 146096) / 365 // [0, 399]
	yr := yoe + era * 400
	doy := doe - (365 * yoe + yoe / 4 - yoe / 100) // [0, 365]
	mp := (5 * doy + 2) / 153 // [0, 11]
	d = doy - (153 * mp + 2) / 5 + 1 // [1, 31]
	m = mp + (3 if mp < 10 else -9) // [1, 12]
	y = yr + (1 if m <= 2 else 0)
	return y, m, d
}

// weekday_from_days returns 0 = Sunday .. 6 = Saturday.
// 1970-01-01 was a Thursday (4).
weekday_from_days :: proc(days: i64) -> i32 {
	r := (days + 4) % 7
	if r < 0 {
		r += 7
	}
	return i32(r)
}

ymd_from_days :: proc(days: i64) -> i32 {
	y, m, d := civil_from_days(days)
	return i32(y * 10000 + m * 100 + d)
}

// floor_div returns floor(a / b) for positive b.
floor_div :: proc(a: i64, b: i64) -> i64 {
	q := a / b
	r := a % b
	if r < 0 {
		q -= 1
	}
	return q
}

// offset_at_utc returns the host UTC offset in seconds at timestamp `utc`.
offset_at_utc :: proc(initial_offset_sec: i32, transitions: []TZ_Transition, utc: i64) -> i32 {
	off := initial_offset_sec
	for t in transitions {
		if utc >= t.at_utc {
			off = t.offset_sec
		} else {
			break
		}
	}
	return off
}

// local_sec_to_utc converts a local wall-clock instant (seconds since 1970-01-01 00:00:00 local)
// into a UTC unix timestamp using the supplied DST transitions.
//
// Rules:
// - Unambiguous time: returns the unique UTC instant where utc + offset(utc) == local_sec.
// - Fall-back ambiguous time (two UTC instants map to local_sec):
//     if prefer_later is false, returns the earlier UTC instant (e.g. window start);
//     if prefer_later is true, returns the later UTC instant (e.g. window end).
// - Spring-forward gap (no UTC instant maps to local_sec):
//     clamps forward to the transition instant `t.at_utc` (first valid instant after the gap).
local_sec_to_utc :: proc(
	initial_offset_sec: i32,
	transitions: []TZ_Transition,
	local_sec: i64,
	prefer_later: bool,
) -> i64 {
	// Walk every contiguous offset segment: (-inf, t[0]), [t[0], t[1]), ..., [t[n-1], +inf).
	n := len(transitions)
	found := false
	best_utc: i64 = 0

	for seg := 0; seg <= n; seg += 1 {
		off := initial_offset_sec if seg == 0 else transitions[seg - 1].offset_sec
		cand := local_sec - i64(off)

		in_seg := true
		if seg > 0 && cand < transitions[seg - 1].at_utc {
			in_seg = false
		}
		if seg < n && cand >= transitions[seg].at_utc {
			in_seg = false
		}
		if in_seg {
			if !found {
				best_utc = cand
				found = true
				if !prefer_later {
					return best_utc
				}
			} else if prefer_later {
				best_utc = cand
			}
		}
	}

	if found {
		return best_utc
	}

	// Spring-forward gap: local_sec fell inside a skipped wall-clock range at some transition.
	// Find the transition where local time jumped over local_sec.
	prev_off := initial_offset_sec
	for t in transitions {
		local_before := t.at_utc + i64(prev_off)
		local_after := t.at_utc + i64(t.offset_sec)
		if local_sec >= local_before && local_sec < local_after {
			return t.at_utc
		}
		prev_off = t.offset_sec
	}

	// Fallback if transitions were unsorted or degenerate.
	return local_sec - i64(initial_offset_sec)
}

// local_day_of_utc returns the host-local day number (days since 1970-01-01) for a UTC timestamp.
local_day_of_utc :: proc(initial_offset_sec: i32, transitions: []TZ_Transition, utc: i64) -> i64 {
	off := offset_at_utc(initial_offset_sec, transitions, utc)
	return floor_div(utc + i64(off), SECONDS_PER_DAY)
}

find_override :: proc(overrides: []Date_Override, ymd: i32) -> (Date_Override, bool) {
	for ov in overrides {
		if ov.date_ymd == ymd {
			return ov, true
		}
	}
	return Date_Override{}, false
}

count_bookings_on_local_day :: proc(req: ^Request, target_day: i64) -> i32 {
	count: i32 = 0
	for b in req.existing_bookings {
		if b.end_utc <= b.start_utc {
			continue
		}
		if local_day_of_utc(req.initial_offset_sec, req.transitions, b.start_utc) == target_day {
			count += 1
		}
	}
	return count
}

conflicts_with_busy :: proc(
	slot_start: i64,
	slot_end: i64,
	buf_before_sec: i64,
	buf_after_sec: i64,
	busy: []Interval,
) -> bool {
	guard_start := slot_start - buf_before_sec
	guard_end := slot_end + buf_after_sec
	for b in busy {
		if b.end_utc <= b.start_utc {
			continue
		}
		if guard_start < b.end_utc && guard_end > b.start_utc {
			return true
		}
	}
	return false
}

// sort_and_dedup_slots sorts slots ascending by start_utc (then end_utc) and removes exact duplicates.
sort_and_dedup_slots :: proc(slots: []Interval) -> int {
	n := len(slots)
	if n <= 1 {
		return n
	}
	// Insertion sort — slots are almost already sorted day-by-day, so this is ~O(n) with zero allocations.
	for i := 1; i < n; i += 1 {
		key := slots[i]
		j := i - 1
		for j >= 0 && (slots[j].start_utc > key.start_utc || (slots[j].start_utc == key.start_utc && slots[j].end_utc > key.end_utc)) {
			slots[j + 1] = slots[j]
			j -= 1
		}
		slots[j + 1] = key
	}

	out := 1
	for i := 1; i < n; i += 1 {
		if slots[i].start_utc != slots[out - 1].start_utc || slots[i].end_utc != slots[out - 1].end_utc {
			slots[out] = slots[i]
			out += 1
		}
	}
	return out
}

// compute_slots writes available slots into `out_slots` and returns (count, status).
// Uses zero heap allocations so it runs identically in native Odin and freestanding_wasm32.
compute_slots :: proc(req: ^Request, out_slots: []Interval) -> (int, u32) {
	if req.duration_min <= 0 || req.range_end_utc <= req.range_start_utc {
		return 0, STATUS_INVALID_INPUT
	}
	if req.buffer_before_min < 0 || req.buffer_after_min < 0 || req.min_notice_min < 0 || req.max_advance_days < 0 || req.max_bookings_per_day < 0 {
		return 0, STATUS_INVALID_INPUT
	}

	step_min := req.step_min
	if step_min <= 0 {
		step_min = req.duration_min
	}

	duration_sec := i64(req.duration_min) * SECONDS_PER_MIN
	step_sec := i64(step_min) * SECONDS_PER_MIN
	buf_before_sec := i64(req.buffer_before_min) * SECONDS_PER_MIN
	buf_after_sec := i64(req.buffer_after_min) * SECONDS_PER_MIN

	earliest_start := req.range_start_utc
	notice_start := req.now_utc + i64(req.min_notice_min) * SECONDS_PER_MIN
	if notice_start > earliest_start {
		earliest_start = notice_start
	}

	latest_end := req.range_end_utc
	max_start_utc := latest_end - duration_sec
	if req.max_advance_days > 0 {
		advance_limit := req.now_utc + i64(req.max_advance_days) * SECONDS_PER_DAY
		if advance_limit < max_start_utc {
			max_start_utc = advance_limit
		}
	}
	if max_start_utc < earliest_start {
		return 0, STATUS_OK
	}

	// Pad local day loop by +-1 day so timezone offsets near midnight never drop a valid window.
	first_day := local_day_of_utc(req.initial_offset_sec, req.transitions, req.range_start_utc) - 1
	last_day := local_day_of_utc(req.initial_offset_sec, req.transitions, req.range_end_utc) + 1

	// Guard against absurd ranges (> 2 years in one call).
	if last_day - first_day > 740 {
		return 0, STATUS_INVALID_INPUT
	}

	count := 0
	day_windows_buf: [64]Minute_Range

	for day := first_day; day <= last_day; day += 1 {
		if req.max_bookings_per_day > 0 {
			if count_bookings_on_local_day(req, day) >= req.max_bookings_per_day {
				continue
			}
		}

		ymd := ymd_from_days(day)
		wd := weekday_from_days(day)

		num_win := 0
		if ov, has_ov := find_override(req.overrides, ymd); has_ov {
			if ov.unavailable {
				continue
			}
			for w in ov.windows {
				if num_win < len(day_windows_buf) && w.end_min > w.start_min {
					day_windows_buf[num_win] = w
					num_win += 1
				}
			}
		} else {
			for ww in req.weekly {
				if ww.weekday == wd && ww.end_min > ww.start_min {
					if num_win < len(day_windows_buf) {
						day_windows_buf[num_win] = Minute_Range{start_min = ww.start_min, end_min = ww.end_min}
						num_win += 1
					}
				}
			}
		}

		if num_win == 0 {
			continue
		}

		day_base_local_sec := day * SECONDS_PER_DAY
		for wi := 0; wi < num_win; wi += 1 {
			w := day_windows_buf[wi]
			if w.start_min < 0 || w.end_min > 1440 || w.end_min <= w.start_min {
				continue
			}
			win_start_utc := local_sec_to_utc(req.initial_offset_sec, req.transitions, day_base_local_sec + i64(w.start_min) * SECONDS_PER_MIN, false)
			win_end_utc := local_sec_to_utc(req.initial_offset_sec, req.transitions, day_base_local_sec + i64(w.end_min) * SECONDS_PER_MIN, true)
			if win_end_utc <= win_start_utc {
				continue
			}

			// Step slots anchored to window start in UTC.
			slot_start := win_start_utc
			if slot_start < earliest_start {
				diff := earliest_start - slot_start
				steps := (diff + step_sec - 1) / step_sec
				slot_start += steps * step_sec
			}

			for slot_start <= max_start_utc && slot_start + duration_sec <= win_end_utc && slot_start + duration_sec <= latest_end {
				slot_end := slot_start + duration_sec
				if !conflicts_with_busy(slot_start, slot_end, buf_before_sec, buf_after_sec, req.busy) {
					if count >= len(out_slots) {
						return count, STATUS_OUTPUT_TOO_SMALL
					}
					out_slots[count] = Interval{start_utc = slot_start, end_utc = slot_end}
					count += 1
				}
				slot_start += step_sec
			}
		}
	}

	count = sort_and_dedup_slots(out_slots[:count])
	return count, STATUS_OK
}

// Binary wire protocol helpers (little-endian, freestanding-safe).
Binary_Reader :: struct {
	data: []u8,
	pos:  int,
}

read_u32 :: proc(r: ^Binary_Reader) -> (u32, bool) {
	if r.pos + 4 > len(r.data) {
		return 0, false
	}
	v := u32(r.data[r.pos]) |
		(u32(r.data[r.pos + 1]) << 8) |
		(u32(r.data[r.pos + 2]) << 16) |
		(u32(r.data[r.pos + 3]) << 24)
	r.pos += 4
	return v, true
}

read_i32 :: proc(r: ^Binary_Reader) -> (i32, bool) {
	v, ok := read_u32(r)
	return transmute(i32)v, ok
}

read_i64 :: proc(r: ^Binary_Reader) -> (i64, bool) {
	if r.pos + 8 > len(r.data) {
		return 0, false
	}
	lo, ok1 := read_u32(r)
	hi, ok2 := read_u32(r)
	if !ok1 || !ok2 {
		return 0, false
	}
	u := u64(lo) | (u64(hi) << 32)
	return transmute(i64)u, true
}

Binary_Writer :: struct {
	data: []u8,
	pos:  int,
}

write_u32 :: proc(w: ^Binary_Writer, v: u32) -> bool {
	if w.pos + 4 > len(w.data) {
		return false
	}
	w.data[w.pos] = u8(v)
	w.data[w.pos + 1] = u8(v >> 8)
	w.data[w.pos + 2] = u8(v >> 16)
	w.data[w.pos + 3] = u8(v >> 24)
	w.pos += 4
	return true
}

write_i64 :: proc(w: ^Binary_Writer, v: i64) -> bool {
	u := transmute(u64)v
	if !write_u32(w, u32(u)) {
		return false
	}
	return write_u32(w, u32(u >> 32))
}

MAX_TRANSITIONS :: 64
MAX_WEEKLY :: 128
MAX_OVERRIDES :: 256
MAX_OVERRIDE_WINDOWS :: 512
MAX_BUSY :: 4096
MAX_BOOKINGS :: 4096
MAX_OUT_SLOTS :: 32000

Scratch :: struct {
	transitions:      [MAX_TRANSITIONS]TZ_Transition,
	weekly:           [MAX_WEEKLY]Weekly_Window,
	overrides:        [MAX_OVERRIDES]Date_Override,
	override_windows: [MAX_OVERRIDE_WINDOWS]Minute_Range,
	busy:             [MAX_BUSY]Interval,
	bookings:         [MAX_BOOKINGS]Interval,
	out_slots:        [MAX_OUT_SLOTS]Interval,
}

write_response :: proc(out_buf: []u8, status: u32, slots: []Interval) -> u32 {
	w := Binary_Writer{data = out_buf, pos = 0}
	if !write_u32(&w, MAGIC) || !write_u32(&w, WIRE_VERSION) || !write_u32(&w, status) || !write_u32(&w, u32(len(slots))) {
		return 0
	}
	for s in slots {
		if !write_i64(&w, s.start_utc) || !write_i64(&w, s.end_utc) {
			return 0
		}
	}
	return u32(w.pos)
}

// compute_slots_wire decodes a binary request from `in_buf`, computes available slots using `scratch`,
// and encodes the binary response into `out_buf`. Returns number of bytes written to `out_buf`.
compute_slots_wire :: proc(in_buf: []u8, out_buf: []u8, scratch: ^Scratch) -> u32 {
	r := Binary_Reader{data = in_buf, pos = 0}

	magic, ok := read_u32(&r)
	if !ok || magic != MAGIC {
		return write_response(out_buf, STATUS_INVALID_INPUT, nil)
	}
	ver, ok_ver := read_u32(&r)
	if !ok_ver || ver != WIRE_VERSION {
		return write_response(out_buf, STATUS_INVALID_INPUT, nil)
	}

	req: Request
	if req.range_start_utc, ok = read_i64(&r); !ok { return write_response(out_buf, STATUS_INVALID_INPUT, nil) }
	if req.range_end_utc, ok = read_i64(&r); !ok { return write_response(out_buf, STATUS_INVALID_INPUT, nil) }
	if req.now_utc, ok = read_i64(&r); !ok { return write_response(out_buf, STATUS_INVALID_INPUT, nil) }
	if req.initial_offset_sec, ok = read_i32(&r); !ok { return write_response(out_buf, STATUS_INVALID_INPUT, nil) }
	if req.duration_min, ok = read_i32(&r); !ok { return write_response(out_buf, STATUS_INVALID_INPUT, nil) }
	if req.step_min, ok = read_i32(&r); !ok { return write_response(out_buf, STATUS_INVALID_INPUT, nil) }
	if req.buffer_before_min, ok = read_i32(&r); !ok { return write_response(out_buf, STATUS_INVALID_INPUT, nil) }
	if req.buffer_after_min, ok = read_i32(&r); !ok { return write_response(out_buf, STATUS_INVALID_INPUT, nil) }
	if req.min_notice_min, ok = read_i32(&r); !ok { return write_response(out_buf, STATUS_INVALID_INPUT, nil) }
	if req.max_advance_days, ok = read_i32(&r); !ok { return write_response(out_buf, STATUS_INVALID_INPUT, nil) }
	if req.max_bookings_per_day, ok = read_i32(&r); !ok { return write_response(out_buf, STATUS_INVALID_INPUT, nil) }

	num_transitions, ok_nt := read_u32(&r)
	num_weekly, ok_nw := read_u32(&r)
	num_overrides, ok_no := read_u32(&r)
	num_busy, ok_nb := read_u32(&r)
	num_bookings, ok_nek := read_u32(&r)
	if !ok_nt || !ok_nw || !ok_no || !ok_nb || !ok_nek {
		return write_response(out_buf, STATUS_INVALID_INPUT, nil)
	}
	if num_transitions > MAX_TRANSITIONS || num_weekly > MAX_WEEKLY || num_overrides > MAX_OVERRIDES || num_busy > MAX_BUSY || num_bookings > MAX_BOOKINGS {
		return write_response(out_buf, STATUS_INVALID_INPUT, nil)
	}

	for i := 0; i < int(num_transitions); i += 1 {
		at_utc, ok1 := read_i64(&r)
		off, ok2 := read_i32(&r)
		_, ok3 := read_i32(&r) // pad
		if !ok1 || !ok2 || !ok3 {
			return write_response(out_buf, STATUS_INVALID_INPUT, nil)
		}
		scratch.transitions[i] = TZ_Transition{at_utc = at_utc, offset_sec = off}
	}
	req.transitions = scratch.transitions[:num_transitions]

	for i := 0; i < int(num_weekly); i += 1 {
		wd, ok1 := read_i32(&r)
		sm, ok2 := read_i32(&r)
		em, ok3 := read_i32(&r)
		if !ok1 || !ok2 || !ok3 {
			return write_response(out_buf, STATUS_INVALID_INPUT, nil)
		}
		scratch.weekly[i] = Weekly_Window{weekday = wd, start_min = sm, end_min = em}
	}
	req.weekly = scratch.weekly[:num_weekly]

	win_cursor := 0
	for i := 0; i < int(num_overrides); i += 1 {
		ymd, ok1 := read_i32(&r)
		unavail, ok2 := read_u32(&r)
		nwin, ok3 := read_u32(&r)
		if !ok1 || !ok2 || !ok3 || win_cursor + int(nwin) > MAX_OVERRIDE_WINDOWS {
			return write_response(out_buf, STATUS_INVALID_INPUT, nil)
		}
		win_start := win_cursor
		for j := 0; j < int(nwin); j += 1 {
			sm, ok4 := read_i32(&r)
			em, ok5 := read_i32(&r)
			if !ok4 || !ok5 {
				return write_response(out_buf, STATUS_INVALID_INPUT, nil)
			}
			scratch.override_windows[win_cursor] = Minute_Range{start_min = sm, end_min = em}
			win_cursor += 1
		}
		scratch.overrides[i] = Date_Override{
			date_ymd    = ymd,
			unavailable = unavail != 0,
			windows     = scratch.override_windows[win_start:win_cursor],
		}
	}
	req.overrides = scratch.overrides[:num_overrides]

	for i := 0; i < int(num_busy); i += 1 {
		s, ok1 := read_i64(&r)
		e, ok2 := read_i64(&r)
		if !ok1 || !ok2 {
			return write_response(out_buf, STATUS_INVALID_INPUT, nil)
		}
		scratch.busy[i] = Interval{start_utc = s, end_utc = e}
	}
	req.busy = scratch.busy[:num_busy]

	for i := 0; i < int(num_bookings); i += 1 {
		s, ok1 := read_i64(&r)
		e, ok2 := read_i64(&r)
		if !ok1 || !ok2 {
			return write_response(out_buf, STATUS_INVALID_INPUT, nil)
		}
		scratch.bookings[i] = Interval{start_utc = s, end_utc = e}
	}
	req.existing_bookings = scratch.bookings[:num_bookings]

	count, status := compute_slots(&req, scratch.out_slots[:])
	if status != STATUS_OK {
		return write_response(out_buf, status, nil)
	}
	return write_response(out_buf, STATUS_OK, scratch.out_slots[:count])
}
