package visical_wasm

import "base:runtime"
import avail ".."

IN_BUF_CAP :: 256 * 1024
OUT_BUF_CAP :: 512 * 1024

@(private = "file")
g_in_buf: [IN_BUF_CAP]u8

@(private = "file")
g_out_buf: [OUT_BUF_CAP]u8

@(private = "file")
g_scratch: avail.Scratch

@(export)
visical_in_ptr :: proc "c" () -> rawptr {
	return &g_in_buf[0]
}

@(export)
visical_in_cap :: proc "c" () -> u32 {
	return IN_BUF_CAP
}

@(export)
visical_out_ptr :: proc "c" () -> rawptr {
	return &g_out_buf[0]
}

@(export)
visical_out_cap :: proc "c" () -> u32 {
	return OUT_BUF_CAP
}

@(export)
visical_compute_slots :: proc "c" (in_len: u32) -> u32 {
	context = runtime.default_context()
	if in_len == 0 || in_len > IN_BUF_CAP {
		return avail.write_response(g_out_buf[:], avail.STATUS_INVALID_INPUT, nil)
	}
	return avail.compute_slots_wire(g_in_buf[:in_len], g_out_buf[:], &g_scratch)
}
