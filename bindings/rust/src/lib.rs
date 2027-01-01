//! Safe bindings to BaudTone. Use [`Modem`] for sample-driven PCM,
//! [`Dtmf`] for keypad audio and [`Phone`] for SIP calls and TIFF fax.
//! Handles are released on drop. Buffers are borrowed only during a call.

mod ffi;
mod modem;
mod sip;

pub use ffi::{RtpStats, Stats};
pub use modem::{Config, Event, EventKind, Link, Modem, Parity, Role, Standard, State};
pub use sip::{Call, FaxTransport, Phone, PhoneConfig, Registration};

use std::{fmt, io};

/// A successful value or a binding or native modem error.
pub type Result<T> = std::result::Result<T, Error>;

/// Native status codes. For a full PCM queue, transmit more audio before retrying.
/// A wrong-mode error indicates incompatible framing, link or media settings.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Error {
    Invalid,
    BadHandle,
    NoCarrier,
    Timeout,
    Full,
    WrongMode,
    Io,
    IncompatibleAbi,
    Unknown(i32),
}

impl fmt::Display for Error {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str(match self {
            Self::Invalid => "invalid argument or document",
            Self::BadHandle => "invalid or closed handle",
            Self::NoCarrier => "carrier lost",
            Self::Timeout => "operation timed out",
            Self::Full => "queue full",
            Self::WrongMode => "operation unavailable in this mode",
            Self::Io => "I/O or protocol error",
            Self::IncompatibleAbi => "expected BaudTone ABI v1",
            Self::Unknown(code) => return write!(f, "unknown BaudTone status {code}"),
        })
    }
}

impl std::error::Error for Error {}

impl From<Error> for io::Error {
    fn from(err: Error) -> Self {
        let kind = match err {
            Error::Invalid => io::ErrorKind::InvalidInput,
            Error::BadHandle | Error::NoCarrier => io::ErrorKind::NotConnected,
            Error::Timeout => io::ErrorKind::TimedOut,
            Error::Full => io::ErrorKind::WouldBlock,
            Error::WrongMode => io::ErrorKind::Unsupported,
            _ => io::ErrorKind::Other,
        };
        io::Error::new(kind, err)
    }
}

fn check(code: i32) -> Result<usize> {
    match code {
        0.. => Ok(code as usize),
        -1 => Err(Error::Invalid),
        -2 => Err(Error::BadHandle),
        -3 => Err(Error::NoCarrier),
        -4 => Err(Error::Timeout),
        -5 => Err(Error::Full),
        -6 => Err(Error::WrongMode),
        -7 => Err(Error::Io),
        _ => Err(Error::Unknown(code)),
    }
}

fn status(code: i32) -> Result<()> {
    check(code).map(|_| ())
}

fn count(n: usize) -> Result<i32> {
    i32::try_from(n).map_err(|_| Error::Invalid)
}

// Only successful constructors produce an owner. Handles are never copied
// out to callers, and a borrow keeps the native object alive across FFI.
struct Handle(u64);

impl Handle {
    fn create(init: impl FnOnce(&mut u64) -> i32) -> Result<Self> {
        if unsafe { ffi::bt_abi_version() } != ffi::ABI {
            return Err(Error::IncompatibleAbi);
        }
        let mut id = 0;
        status(init(&mut id))?;
        Ok(Self(id))
    }

    fn retrains(&self) -> Result<u64> {
        let mut count = 0;
        status(unsafe { ffi::bt_retrains(self.0, &mut count) })?;
        Ok(count)
    }

    fn close(&mut self) -> Result<()> {
        let id = std::mem::take(&mut self.0);
        if id == 0 {
            return Ok(());
        }
        status(unsafe { ffi::bt_destroy(id) })
    }

    fn link_stats(&self) -> Result<LinkStats> {
        let mut stats = ffi::LinkStats::default();
        status(unsafe { ffi::bt_link_stats(self.0, &mut stats) })?;
        Ok(LinkStats {
            tx_frames: stats.tx_frames,
            rx_frames: stats.rx_frames,
            bad_frames: stats.bad_frames,
            retransmissions: stats.retransmissions,
            tx_octets: stats.tx_octets,
            rx_octets: stats.rx_octets,
            tx_compression: stats.tx_compression != 0,
            rx_compression: stats.rx_compression != 0,
        })
    }
}

impl Drop for Handle {
    fn drop(&mut self) {
        let _ = self.close();
    }
}

/// LAPM frame counts and negotiated V.42bis compression directions.
#[derive(Debug, Clone, Copy)]
pub struct LinkStats {
    pub tx_frames: u64,
    pub rx_frames: u64,
    pub bad_frames: u64,
    pub retransmissions: u64,
    pub tx_octets: u64,
    pub rx_octets: u64,
    pub tx_compression: bool,
    pub rx_compression: bool,
}

/// In-band keypad generator and detector. Reuse across audio blocks.
pub struct Dtmf {
    handle: Handle,
}

impl Dtmf {
    /// Zero values select 8 kHz, 100 ms tone, 70 ms gap and -10 dBm0.
    pub fn new(rate: u32, tone_ms: u32, gap_ms: u32, level_dbm0: f64) -> Result<Self> {
        let handle = Handle::create(|out| unsafe {
            ffi::bt_dtmf_create(rate, tone_ms, gap_ms, level_dbm0, out)
        })?;
        Ok(Self { handle })
    }

    /// Queue ASCII keypad digits. Returns [`Error::Full`] for insufficient space.
    pub fn queue(&self, keys: &str) -> Result<()> {
        status(unsafe {
            ffi::bt_dtmf_queue(self.handle.0, keys.as_ptr().cast(), count(keys.len())?)
        })
    }

    /// Returns the number of samples in use, including inter-digit gaps.
    pub fn generate(&self, pcm: &mut [i16]) -> Result<usize> {
        check(unsafe { ffi::bt_dtmf_generate(self.handle.0, pcm.as_mut_ptr(), count(pcm.len())?) })
    }

    /// Writes ASCII digits. Provide at least `1 + pcm.len() / 160` bytes.
    pub fn detect(&self, pcm: &[i16], digits: &mut [u8]) -> Result<usize> {
        if digits.len() < 1 + pcm.len() / 160 {
            return Err(Error::Invalid);
        }
        check(unsafe {
            ffi::bt_dtmf_detect(
                self.handle.0,
                pcm.as_ptr(),
                count(pcm.len())?,
                digits.as_mut_ptr().cast(),
                count(digits.len())?,
            )
        })
    }
}
