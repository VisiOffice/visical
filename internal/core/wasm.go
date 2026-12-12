package core

import (
	"context"
	_ "embed"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

//go:embed visical_core.wasm
var coreWASM []byte

const (
	wireMagic            uint32 = 0x5643414C // "VCAL"
	wireVersion          uint32 = 1
	statusOK             uint32 = 0
	statusInvalidInput   uint32 = 1
	statusOutputTooSmall uint32 = 2
)

type WeeklyWindow struct {
	Weekday  int32 `json:"weekday"`   // 0=Sun..6=Sat
	StartMin int32 `json:"start_min"` // 0..1440
	EndMin   int32 `json:"end_min"`   // 0..1440
}

type MinuteRange struct {
	StartMin int32 `json:"start_min"`
	EndMin   int32 `json:"end_min"`
}

type DateOverride struct {
	DateYMD     int32         `json:"date_ymd"` // YYYYMMDD
	Unavailable bool          `json:"unavailable"`
	Windows     []MinuteRange `json:"windows,omitempty"`
}

type Interval struct {
	StartUTC int64 `json:"start_utc"`
	EndUTC   int64 `json:"end_utc"`
}

type Request struct {
	RangeStart        time.Time
	RangeEnd          time.Time
	Now               time.Time
	HostTimezone      string
	DurationMin       int32
	StepMin           int32
	BufferBeforeMin   int32
	BufferAfterMin    int32
	MinNoticeMin      int32
	MaxAdvanceDays    int32
	MaxBookingsPerDay int32
	Weekly            []WeeklyWindow
	Overrides         []DateOverride
	Busy              []Interval
	ExistingBookings  []Interval
}

type instance struct {
	mod       api.Module
	inPtr     uint32
	inCap     uint32
	outPtr    uint32
	outCap    uint32
	computeFn api.Function
}

// Engine executes the compiled Odin availability WebAssembly module via wazero.
// It is safe for concurrent use across goroutines.
type Engine struct {
	rt       wazero.Runtime
	compiled wazero.CompiledModule
	pool     sync.Pool
	mu       sync.Mutex
	created  []*instance
}

func NewEngine(ctx context.Context) (*Engine, error) {
	rt := wazero.NewRuntime(ctx)
	compiled, err := rt.CompileModule(ctx, coreWASM)
	if err != nil {
		_ = rt.Close(ctx)
		return nil, fmt.Errorf("compile visical_core.wasm: %w", err)
	}
	return &Engine{
		rt:       rt,
		compiled: compiled,
	}, nil
}

func (e *Engine) Close(ctx context.Context) error {
	return e.rt.Close(ctx)
}

func (e *Engine) acquire(ctx context.Context) (*instance, error) {
	if v := e.pool.Get(); v != nil {
		return v.(*instance), nil
	}
	cfg := wazero.NewModuleConfig().WithName("")
	mod, err := e.rt.InstantiateModule(ctx, e.compiled, cfg)
	if err != nil {
		return nil, fmt.Errorf("instantiate visical_core.wasm: %w", err)
	}
	callU32 := func(name string) (uint32, error) {
		fn := mod.ExportedFunction(name)
		if fn == nil {
			return 0, fmt.Errorf("missing export %s", name)
		}
		res, err := fn.Call(ctx)
		if err != nil {
			return 0, err
		}
		return uint32(res[0]), nil
	}
	inPtr, err := callU32("visical_in_ptr")
	if err != nil {
		_ = mod.Close(ctx)
		return nil, err
	}
	inCap, err := callU32("visical_in_cap")
	if err != nil {
		_ = mod.Close(ctx)
		return nil, err
	}
	outPtr, err := callU32("visical_out_ptr")
	if err != nil {
		_ = mod.Close(ctx)
		return nil, err
	}
	outCap, err := callU32("visical_out_cap")
	if err != nil {
		_ = mod.Close(ctx)
		return nil, err
	}
	computeFn := mod.ExportedFunction("visical_compute_slots")
	if computeFn == nil {
		_ = mod.Close(ctx)
		return nil, errors.New("missing export visical_compute_slots")
	}

	inst := &instance{
		mod:       mod,
		inPtr:     inPtr,
		inCap:     inCap,
		outPtr:    outPtr,
		outCap:    outCap,
		computeFn: computeFn,
	}
	e.mu.Lock()
	e.created = append(e.created, inst)
	e.mu.Unlock()
	return inst, nil
}

func (e *Engine) release(inst *instance) {
	e.pool.Put(inst)
}

func encodeRequest(req Request, initOff int32, transitions []TZTransition) []byte {
	// Header: 2*u32 + 3*i64 + 8*i32 + 5*u32 = 8 + 24 + 32 + 20 = 84 bytes
	size := 84 +
		len(transitions)*16 +
		len(req.Weekly)*12 +
		len(req.Busy)*16 +
		len(req.ExistingBookings)*16
	for _, ov := range req.Overrides {
		size += 12 + len(ov.Windows)*8
	}

	buf := make([]byte, 0, size)
	putU32 := func(v uint32) { buf = binary.LittleEndian.AppendUint32(buf, v) }
	putI32 := func(v int32) { buf = binary.LittleEndian.AppendUint32(buf, uint32(v)) }
	putI64 := func(v int64) { buf = binary.LittleEndian.AppendUint64(buf, uint64(v)) }

	putU32(wireMagic)
	putU32(wireVersion)
	putI64(req.RangeStart.Unix())
	putI64(req.RangeEnd.Unix())
	putI64(req.Now.Unix())
	putI32(initOff)
	putI32(req.DurationMin)
	putI32(req.StepMin)
	putI32(req.BufferBeforeMin)
	putI32(req.BufferAfterMin)
	putI32(req.MinNoticeMin)
	putI32(req.MaxAdvanceDays)
	putI32(req.MaxBookingsPerDay)
	putU32(uint32(len(transitions)))
	putU32(uint32(len(req.Weekly)))
	putU32(uint32(len(req.Overrides)))
	putU32(uint32(len(req.Busy)))
	putU32(uint32(len(req.ExistingBookings)))

	for _, t := range transitions {
		putI64(t.AtUTC)
		putI32(t.OffsetSec)
		putI32(0)
	}
	for _, w := range req.Weekly {
		putI32(w.Weekday)
		putI32(w.StartMin)
		putI32(w.EndMin)
	}
	for _, ov := range req.Overrides {
		putI32(ov.DateYMD)
		if ov.Unavailable {
			putU32(1)
		} else {
			putU32(0)
		}
		putU32(uint32(len(ov.Windows)))
		for _, r := range ov.Windows {
			putI32(r.StartMin)
			putI32(r.EndMin)
		}
	}
	for _, b := range req.Busy {
		putI64(b.StartUTC)
		putI64(b.EndUTC)
	}
	for _, b := range req.ExistingBookings {
		putI64(b.StartUTC)
		putI64(b.EndUTC)
	}
	return buf
}

// ComputeSlots runs the Odin availability core in WASM and returns open slots in UTC.
func (e *Engine) ComputeSlots(ctx context.Context, req Request) ([]Interval, error) {
	tzName := req.HostTimezone
	if tzName == "" {
		tzName = "UTC"
	}
	loc, err := time.LoadLocation(tzName)
	if err != nil {
		return nil, fmt.Errorf("invalid timezone %q: %w", tzName, err)
	}
	initOff, transitions := ExtractTransitions(loc, req.RangeStart, req.RangeEnd)
	payload := encodeRequest(req, initOff, transitions)

	inst, err := e.acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer e.release(inst)

	if uint32(len(payload)) > inst.inCap {
		return nil, fmt.Errorf("request payload (%d bytes) exceeds WASM buffer (%d bytes)", len(payload), inst.inCap)
	}
	if !inst.mod.Memory().Write(inst.inPtr, payload) {
		return nil, errors.New("failed to write request to WASM memory")
	}

	res, err := inst.computeFn.Call(ctx, uint64(len(payload)))
	if err != nil {
		return nil, fmt.Errorf("visical_compute_slots: %w", err)
	}
	outLen := uint32(res[0])
	if outLen < 16 || outLen > inst.outCap {
		return nil, fmt.Errorf("unexpected WASM response length: %d", outLen)
	}

	outBytes, ok := inst.mod.Memory().Read(inst.outPtr, outLen)
	if !ok {
		return nil, errors.New("failed to read response from WASM memory")
	}

	magic := binary.LittleEndian.Uint32(outBytes[0:4])
	ver := binary.LittleEndian.Uint32(outBytes[4:8])
	status := binary.LittleEndian.Uint32(outBytes[8:12])
	numSlots := binary.LittleEndian.Uint32(outBytes[12:16])

	if magic != wireMagic || ver != wireVersion {
		return nil, fmt.Errorf("corrupt WASM response header: magic=%x ver=%d", magic, ver)
	}
	switch status {
	case statusOK:
	case statusInvalidInput:
		return nil, errors.New("availability core rejected invalid input")
	case statusOutputTooSmall:
		return nil, errors.New("availability core output buffer too small")
	default:
		return nil, fmt.Errorf("unknown availability core status: %d", status)
	}

	expectedLen := 16 + numSlots*16
	if outLen < expectedLen {
		return nil, fmt.Errorf("truncated WASM response: got %d, want %d", outLen, expectedLen)
	}

	slots := make([]Interval, numSlots)
	for i := uint32(0); i < numSlots; i++ {
		off := 16 + i*16
		slots[i] = Interval{
			StartUTC: int64(binary.LittleEndian.Uint64(outBytes[off : off+8])),
			EndUTC:   int64(binary.LittleEndian.Uint64(outBytes[off+8 : off+16])),
		}
	}
	return slots, nil
}

// IsSlotAvailable guarantees the invariant "a slot that is shown can be booked"
// by running the exact same Odin availability calculation for the slot's day window.
func (e *Engine) IsSlotAvailable(ctx context.Context, req Request, startUTC, endUTC time.Time) (bool, error) {
	req.RangeStart = startUTC.UTC().Add(-24 * time.Hour)
	req.RangeEnd = endUTC.UTC().Add(24 * time.Hour)
	slots, err := e.ComputeSlots(ctx, req)
	if err != nil {
		return false, err
	}
	wantS := startUTC.Unix()
	wantE := endUTC.Unix()
	for _, s := range slots {
		if s.StartUTC == wantS && s.EndUTC == wantE {
			return true, nil
		}
	}
	return false, nil
}
