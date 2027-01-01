use crate::{check, count, ffi, status, Error, Handle, LinkStats, Result, Stats};

/// Local modem profile. Capped V.32bis profiles also allow lower rates.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
#[repr(u32)]
pub enum Standard {
    V21 = 1,
    V23 = 2,
    Bell103 = 3,
    V22 = 4,
    Bell212A = 5,
    V22bis = 6,
    V32 = 7,
    V32At4800 = 8,
    V32bis = 9,
    V32bisAt12000 = 10,
    V32bisAt9600 = 11,
    V32bisAt7200 = 12,
    V32bisAt4800 = 13,
    /// Negotiate V.8 or detect a legacy peer on duplex 8000 Hz PCM.
    Auto = 14,
}

/// Set opposite roles on a PCM pair. SIP selects the role automatically.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
#[repr(u32)]
pub enum Role {
    Originate = 0,
    Answer = 1,
}

/// Optional parity bit in asynchronous serial framing.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
#[repr(u32)]
pub enum Parity {
    None = 0,
    Even = 1,
    Odd = 2,
}

/// V.42 requires LAPM in duplex 8N1 byte mode. V.42bis also offers compression.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
#[repr(u32)]
pub enum Link {
    Off = 0,
    V42 = 1,
    V42bis = 2,
}

/// Defaults to a V.21 caller, 8 kHz mono, 8N1 with a 100 ms lead.
#[derive(Debug, Clone, Copy)]
pub struct Config {
    pub standard: Standard,
    /// Cap [`Standard::Auto`] at 1200, 2400, 4800, 7200, 9600, 12000 or
    /// 14400 bit/s. Zero leaves the profile unchanged.
    pub max_rate: u32,
    /// Time below the carrier threshold before disconnect (1–3600000 ms).
    /// Zero selects the library default of 60 ms.
    pub carrier_loss_ms: u32,
    pub role: Role,
    pub link: Link,
    /// Enable V.32bis retraining. Use LAPM to recover in-flight data.
    pub auto_retrain: bool,
    pub sample_rate: u32,
    pub data_bits: u32,
    pub parity: Parity,
    pub stop_bits: u32,
    /// Swap V.23's 75 and 1200 bit/s directions.
    pub reverse_channels: bool,
    /// Bypass serial framing. Read and write one bit per byte.
    pub raw_bits: bool,
    /// Hold queued data until carrier acquisition and the end of the lead.
    pub wait_carrier: bool,
    /// Disable the initial mark preamble.
    pub immediate: bool,
    pub lead_ms: u32,
    pub timeout_ms: u32,
    pub delay_ms: u32,
    pub answer_tone_ms: u32,
    pub tx_level_dbm0: f64,
    pub threshold_dbm0: f64,
}

impl Default for Config {
    fn default() -> Self {
        Self {
            standard: Standard::V21,
            max_rate: 0,
            carrier_loss_ms: 0,
            role: Role::Originate,
            link: Link::Off,
            auto_retrain: false,
            sample_rate: 8000,
            data_bits: 8,
            parity: Parity::None,
            stop_bits: 1,
            reverse_channels: false,
            raw_bits: false,
            wait_carrier: false,
            immediate: false,
            lead_ms: 100,
            timeout_ms: 0,
            delay_ms: 0,
            answer_tone_ms: 0,
            tx_level_dbm0: -14.0,
            threshold_dbm0: -42.0,
        }
    }
}

impl Config {
    pub(crate) fn line_options(&self) -> ffi::LineOptions {
        ffi::LineOptions {
            max_rate: self.max_rate,
            carrier_loss_ms: self.carrier_loss_ms,
        }
    }

    pub(crate) fn link_flags(&self) -> u32 {
        self.link as u32 | if self.auto_retrain { 0x100 } else { 0 }
    }

    pub(crate) fn native(&self) -> ffi::Config {
        ffi::Config {
            abi: ffi::ABI,
            standard: self.standard as u32,
            role: self.role as u32,
            sample_rate: self.sample_rate,
            data_bits: self.data_bits,
            parity: self.parity as u32,
            stop_bits: self.stop_bits,
            reverse_channels: self.reverse_channels.into(),
            raw_bits: self.raw_bits.into(),
            wait_carrier: self.wait_carrier.into(),
            immediate: self.immediate.into(),
            lead_ms: self.lead_ms,
            timeout_ms: self.timeout_ms,
            delay_ms: self.delay_ms,
            answer_tone_ms: self.answer_tone_ms,
            tx_level_dbm0: self.tx_level_dbm0,
            threshold_dbm0: self.threshold_dbm0,
        }
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
/// Modem lifecycle from idle through training, connection and teardown.
pub enum State {
    Idle,
    Originating,
    Answering,
    Handshake,
    Training,
    Connected,
    Disconnected,
    Closed,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
/// Reason for a queued modem event.
pub enum EventKind {
    CarrierDetected,
    CarrierLost,
    TrainingStarted,
    TrainingCompleted,
    TrainingFailed,
    ConnectionEstablished,
    FramingError,
    ParityError,
    BufferOverflow,
    Break,
    AnswerTone,
    RateNegotiated,
    LinkEstablished,
    LinkFailed,
    StandardSelected,
    Unknown(i32),
}

#[derive(Debug, Clone, Copy)]
/// Notification timestamped by the receive sample counter.
pub struct Event {
    pub sample_index: u64,
    pub value: f64,
    pub kind: EventKind,
    pub error: Option<Error>,
}

/// Nonblocking modem. Both PCM directions use signed mono samples.
pub struct Modem {
    handle: Handle,
    raw: bool,
}

impl Modem {
    /// Validate the profile and create an idle modem. Pump both PCM directions to train.
    pub fn new(config: Config) -> Result<Self> {
        let handle = Handle::create(|out| unsafe {
            ffi::bt_create_ex(
                &config.native(),
                config.link_flags(),
                &config.line_options(),
                out,
            )
        })?;
        Ok(Self {
            handle,
            raw: config.raw_bits,
        })
    }

    /// One-way recording mode, without the bidirectional handshake.
    pub fn simplex(config: Config) -> Result<Self> {
        if config.link != Link::Off || config.auto_retrain {
            return Err(Error::WrongMode);
        }
        let handle = Handle::create(|out| unsafe {
            ffi::bt_create_simplex_ex(&config.native(), &config.line_options(), out)
        })?;
        Ok(Self {
            handle,
            raw: config.raw_bits,
        })
    }

    /// Start explicitly. PCM transfers and writes start an idle modem automatically.
    pub fn start(&self) -> Result<()> {
        status(unsafe { ffi::bt_start(self.handle.0) })
    }

    /// Clear queues and counters and return to idle with the same configuration.
    pub fn reset(&self) -> Result<()> {
        status(unsafe { ffi::bt_reset(self.handle.0) })
    }

    /// Disconnect. Read buffered input before resetting.
    pub fn hangup(&self) -> Result<()> {
        status(unsafe { ffi::bt_hangup(self.handle.0) })
    }

    /// Queue a serial BREAK in milliseconds. Requires byte mode without LAPM.
    pub fn send_break(&self, ms: u32) -> Result<()> {
        status(unsafe { ffi::bt_send_break(self.handle.0, ms) })
    }

    /// True after training and any required link setup.
    pub fn carrier(&self) -> Result<bool> {
        Ok(check(unsafe { ffi::bt_carrier(self.handle.0) })? != 0)
    }

    /// Read the current training or connection state.
    pub fn state(&self) -> Result<State> {
        Ok(match check(unsafe { ffi::bt_state(self.handle.0) })? {
            0 => State::Idle,
            1 => State::Originating,
            2 => State::Answering,
            3 => State::Handshake,
            4 => State::Training,
            5 => State::Connected,
            6 => State::Disconnected,
            7 => State::Closed,
            n => return Err(Error::Unknown(n as i32)),
        })
    }

    /// Fill the entire buffer, including training or idle samples.
    pub fn transmit(&self, pcm: &mut [i16]) -> Result<()> {
        status(unsafe { ffi::bt_transmit(self.handle.0, pcm.as_mut_ptr(), count(pcm.len())?) })
    }

    /// Decode incoming mono samples at the configured sample rate.
    pub fn receive(&self, pcm: &[i16]) -> Result<()> {
        status(unsafe { ffi::bt_receive(self.handle.0, pcm.as_ptr(), count(pcm.len())?) })
    }

    /// Queue bytes, or unpacked bits (0 or 1) in raw mode. May accept a prefix.
    pub fn write(&self, src: &[u8]) -> Result<usize> {
        let write = if self.raw {
            ffi::bt_write_bits
        } else {
            ffi::bt_write
        };
        check(unsafe { write(self.handle.0, src.as_ptr(), count(src.len())?) })
    }

    /// Read available bytes or unpacked bits. Zero means the queue is empty.
    pub fn read(&self, dst: &mut [u8]) -> Result<usize> {
        let read = if self.raw {
            ffi::bt_read_bits
        } else {
            ffi::bt_read
        };
        check(unsafe { read(self.handle.0, dst.as_mut_ptr(), count(dst.len())?) })
    }

    /// Return PCM counters and receiver measurements without clearing them.
    pub fn stats(&self) -> Result<Stats> {
        let mut stats = Stats::default();
        status(unsafe { ffi::bt_stats(self.handle.0, &mut stats) })?;
        Ok(stats)
    }

    /// Number of retrains since creation or reset.
    pub fn retrains(&self) -> Result<u64> {
        self.handle.retrains()
    }

    /// Snapshot of LAPM frame counts and compression directions.
    pub fn link_stats(&self) -> Result<LinkStats> {
        self.handle.link_stats()
    }

    /// Transmit bit/s, zero before carrier acquisition.
    pub fn tx_bit_rate(&self) -> Result<u32> {
        Ok(check(unsafe { ffi::bt_tx_bit_rate(self.handle.0) })? as u32)
    }

    /// Receive bit/s, zero before carrier acquisition.
    pub fn rx_bit_rate(&self) -> Result<u32> {
        Ok(check(unsafe { ffi::bt_rx_bit_rate(self.handle.0) })? as u32)
    }

    /// Remove the oldest queued event, or return `Ok(None)` when empty.
    pub fn next_event(&self) -> Result<Option<Event>> {
        let mut e = ffi::Event::default();
        if check(unsafe { ffi::bt_next_event(self.handle.0, &mut e) })? == 0 {
            return Ok(None);
        }
        let kind = match e.kind {
            1 => EventKind::CarrierDetected,
            2 => EventKind::CarrierLost,
            3 => EventKind::TrainingStarted,
            4 => EventKind::TrainingCompleted,
            5 => EventKind::TrainingFailed,
            6 => EventKind::ConnectionEstablished,
            7 => EventKind::FramingError,
            8 => EventKind::ParityError,
            9 => EventKind::BufferOverflow,
            10 => EventKind::Break,
            11 => EventKind::AnswerTone,
            12 => EventKind::RateNegotiated,
            13 => EventKind::LinkEstablished,
            14 => EventKind::LinkFailed,
            15 => EventKind::StandardSelected,
            n => EventKind::Unknown(n),
        };
        Ok(Some(Event {
            sample_index: e.sample_index,
            value: e.value,
            kind,
            error: check(e.error).err(),
        }))
    }
}
