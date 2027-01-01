//! Private declarations for include/baudtone.h, ABI v1. All lengths are
//! element counts. Native functions borrow buffers only for the call.
use std::ffi::c_char;

pub const ABI: u32 = 1;

#[repr(C)]
pub struct Config {
    pub abi: u32,
    pub standard: u32,
    pub role: u32,
    pub sample_rate: u32,
    pub data_bits: u32,
    pub parity: u32,
    pub stop_bits: u32,
    pub reverse_channels: u32,
    pub raw_bits: u32,
    pub wait_carrier: u32,
    pub immediate: u32,
    pub lead_ms: u32,
    pub timeout_ms: u32,
    pub delay_ms: u32,
    pub answer_tone_ms: u32,
    pub tx_level_dbm0: f64,
    pub threshold_dbm0: f64,
}

#[repr(C)]
pub struct LineOptions {
    pub max_rate: u32,
    pub carrier_loss_ms: u32,
}

/// Cumulative PCM counters and receiver measurements.
#[derive(Debug, Default, Clone, Copy)]
#[repr(C)]
pub struct Stats {
    pub rx_bytes: u64,
    pub tx_bytes: u64,
    pub rx_bits: u64,
    pub tx_bits: u64,
    pub rx_samples: u64,
    pub tx_samples: u64,
    pub framing_errors: u64,
    pub parity_errors: u64,
    pub breaks: u64,
    pub overflows: u64,
    pub dropped_events: u64,
    pub carrier_frequency: f64,
    pub signal_level_dbm0: f64,
    pub timing_error: f64,
}

#[derive(Default)]
#[repr(C)]
pub struct LinkStats {
    pub tx_frames: u64,
    pub rx_frames: u64,
    pub bad_frames: u64,
    pub retransmissions: u64,
    pub tx_octets: u64,
    pub rx_octets: u64,
    pub tx_compression: u32,
    pub rx_compression: u32,
}

#[derive(Default)]
#[repr(C)]
pub struct Event {
    pub sample_index: u64,
    pub value: f64,
    pub kind: i32,
    pub error: i32,
}

/// Audio packet counts, missing 8 kHz samples, jitter in ns and clock drift in ppm.
#[repr(C)]
#[derive(Debug, Default, Clone, Copy)]
pub struct RtpStats {
    pub received: u64,
    pub sent: u64,
    pub reordered: u64,
    pub late: u64,
    pub duplicates: u64,
    pub dropped: u64,
    pub missing_samples: u64,
    pub jitter_ns: u64,
    pub codec_changes: u64,
    pub switch_failures: u64,
    pub clock_drift_ppm: f64,
}

extern "C" {
    pub fn bt_abi_version() -> u32;
    pub fn bt_create_ex(
        config: *const Config,
        link: u32,
        options: *const LineOptions,
        out: *mut u64,
    ) -> i32;
    pub fn bt_create_simplex_ex(
        config: *const Config,
        options: *const LineOptions,
        out: *mut u64,
    ) -> i32;
    pub fn bt_destroy(h: u64) -> i32;
    pub fn bt_reset(h: u64) -> i32;
    pub fn bt_start(h: u64) -> i32;
    pub fn bt_hangup(h: u64) -> i32;
    pub fn bt_carrier(h: u64) -> i32;
    pub fn bt_state(h: u64) -> i32;
    pub fn bt_tx_bit_rate(h: u64) -> i32;
    pub fn bt_rx_bit_rate(h: u64) -> i32;
    pub fn bt_receive(h: u64, pcm: *const i16, count: i32) -> i32;
    pub fn bt_transmit(h: u64, pcm: *mut i16, count: i32) -> i32;
    pub fn bt_write(h: u64, src: *const u8, count: i32) -> i32;
    pub fn bt_read(h: u64, dst: *mut u8, count: i32) -> i32;
    pub fn bt_write_bits(h: u64, src: *const u8, count: i32) -> i32;
    pub fn bt_read_bits(h: u64, dst: *mut u8, count: i32) -> i32;
    pub fn bt_send_break(h: u64, ms: u32) -> i32;
    pub fn bt_stats(h: u64, out: *mut Stats) -> i32;
    pub fn bt_link_stats(h: u64, out: *mut LinkStats) -> i32;
    pub fn bt_retrains(h: u64, out: *mut u64) -> i32;
    pub fn bt_next_event(h: u64, out: *mut Event) -> i32;

    pub fn bt_dtmf_create(rate: u32, tone: u32, gap: u32, level: f64, out: *mut u64) -> i32;
    pub fn bt_dtmf_queue(h: u64, keys: *const c_char, count: i32) -> i32;
    pub fn bt_dtmf_generate(h: u64, pcm: *mut i16, count: i32) -> i32;
    pub fn bt_dtmf_detect(
        h: u64,
        pcm: *const i16,
        count: i32,
        digits: *mut c_char,
        capacity: i32,
    ) -> i32;

    pub fn bt_phone_create_media(
        ip: *const c_char,
        port: u16,
        user: *const c_char,
        password: *const c_char,
        codecs: *const c_char,
        jitter_ms: u32,
        auto_g711: u32,
        out: *mut u64,
    ) -> i32;
    pub fn bt_call_codec(h: u64, dst: *mut c_char, capacity: i32) -> i32;
    pub fn bt_register(
        h: u64,
        uri: *const c_char,
        expiry_s: u32,
        keepalive_s: u32,
        ms: u32,
        out: *mut u64,
    ) -> i32;
    pub fn bt_registration_done(h: u64) -> i32;
    pub fn bt_call_rtp_stats(h: u64, out: *mut RtpStats) -> i32;
    pub fn bt_call_renegotiate(h: u64, codec: *const c_char, ms: u32) -> i32;
    pub fn bt_dial_ex(
        h: u64,
        uri: *const c_char,
        config: *const Config,
        link: u32,
        options: *const LineOptions,
        ms: u32,
        out: *mut u64,
    ) -> i32;
    pub fn bt_accept_ex(
        h: u64,
        config: *const Config,
        link: u32,
        options: *const LineOptions,
        ms: u32,
        out: *mut u64,
    ) -> i32;
    pub fn bt_call_deadline(h: u64, ms: u32) -> i32;
    pub fn bt_call_drain(h: u64, ms: u32) -> i32;
    pub fn bt_call_send_dtmf(h: u64, keys: *const c_char, count: i32, ms: u32) -> i32;
    pub fn bt_call_read_dtmf(h: u64, ms: u32) -> i32;
    pub fn bt_call_read(h: u64, dst: *mut u8, count: i32) -> i32;
    pub fn bt_call_write(h: u64, src: *const u8, count: i32) -> i32;
    pub fn bt_fax_send(h: u64, uri: *const c_char, path: *const c_char, ms: u32) -> i32;
    pub fn bt_fax_receive(h: u64, path: *const c_char, ms: u32) -> i32;
    pub fn bt_fax_send_t38(h: u64, uri: *const c_char, path: *const c_char, ms: u32) -> i32;
    pub fn bt_fax_receive_t38(h: u64, path: *const c_char, ms: u32) -> i32;
}
