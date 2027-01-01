use crate::{check, count, ffi, status, Config, Error, Handle, LinkStats, Result};
use std::ffi::CString;
use std::io::{self, Read, Write};
use std::path::Path;
use std::sync::Arc;

fn string(s: &str) -> Result<CString> {
    CString::new(s).map_err(|_| Error::Invalid)
}

fn filename(path: &Path) -> Result<CString> {
    #[cfg(unix)]
    {
        use std::os::unix::ffi::OsStrExt;
        CString::new(path.as_os_str().as_bytes()).map_err(|_| Error::Invalid)
    }
    #[cfg(not(unix))]
    string(path.to_str().ok_or(Error::Invalid)?)
}

/// Defaults to loopback, an ephemeral UDP port, PCMA then PCMU and no credentials.
#[derive(Default)]
pub struct PhoneConfig<'a> {
    pub bind_ip: &'a str,
    pub port: u16,
    pub username: &'a str,
    pub password: &'a str,
    pub mulaw: bool,
    pub jitter_ms: u32,
    pub auto_g711: bool,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
/// Select audio over G.711 or a direct T.38 image session.
pub enum FaxTransport {
    G711,
    T38,
}

/// SIP endpoint. Clones and connected calls share the same UDP listener.
#[derive(Clone)]
pub struct Phone {
    handle: Arc<Handle>,
}

/// A refreshing contact binding. Drop unregisters; close also returns terminal errors.
pub struct Registration {
    handle: Handle,
    _phone: Phone,
}

impl Registration {
    /// True when the refresh loop has stopped.
    pub fn done(&self) -> Result<bool> {
        Ok(check(unsafe { ffi::bt_registration_done(self.handle.0) })? != 0)
    }
    /// Unregister and report any terminal registration error.
    pub fn close(mut self) -> Result<()> {
        self.handle.close()
    }
}

impl Phone {
    /// Bind a UDP phone offering PCMA and PCMU. Port zero selects a free port.
    pub fn new(config: PhoneConfig<'_>) -> Result<Self> {
        let names = if config.mulaw {
            "PCMU,PCMA"
        } else {
            "PCMA,PCMU"
        };
        Self::with_codecs(config, names)
    }

    /// Use an ordered codec list such as "PCMA,PCMU,G726-40" instead of mulaw.
    pub fn with_codecs(config: PhoneConfig<'_>, codecs: &str) -> Result<Self> {
        let names = string(codecs)?;
        let ip = string(config.bind_ip)?;
        let user = string(config.username)?;
        let password = string(config.password)?;
        let handle = Handle::create(|out| unsafe {
            ffi::bt_phone_create_media(
                ip.as_ptr(),
                config.port,
                user.as_ptr(),
                password.as_ptr(),
                names.as_ptr(),
                config.jitter_ms,
                config.auto_g711.into(),
                out,
            )
        })?;
        Ok(Self {
            handle: Arc::new(handle),
        })
    }

    /// Zero expiry requests one hour. Zero keepalive disables OPTIONS.
    pub fn register(
        &self,
        uri: &str,
        expiry_s: u32,
        keepalive_s: u32,
        timeout_ms: u32,
    ) -> Result<Registration> {
        let uri = string(uri)?;
        let handle = Handle::create(|out| unsafe {
            ffi::bt_register(
                self.handle.0,
                uri.as_ptr(),
                expiry_s,
                keepalive_s,
                timeout_ms,
                out,
            )
        })?;
        Ok(Registration {
            handle,
            _phone: self.clone(),
        })
    }

    /// Dial a complete SIP URI and wait for carrier. Zero timeout waits indefinitely.
    pub fn dial(&self, uri: &str, config: Config, timeout_ms: u32) -> Result<Call> {
        let uri = string(uri)?;
        let handle = Handle::create(|out| unsafe {
            ffi::bt_dial_ex(
                self.handle.0,
                uri.as_ptr(),
                &config.native(),
                config.link_flags(),
                &config.line_options(),
                timeout_ms,
                out,
            )
        })?;
        Ok(Call {
            handle,
            _phone: self.clone(),
        })
    }

    /// Answer the next SIP data call and wait for carrier.
    pub fn accept(&self, config: Config, timeout_ms: u32) -> Result<Call> {
        let handle = Handle::create(|out| unsafe {
            ffi::bt_accept_ex(
                self.handle.0,
                &config.native(),
                config.link_flags(),
                &config.line_options(),
                timeout_ms,
                out,
            )
        })?;
        Ok(Call {
            handle,
            _phone: self.clone(),
        })
    }

    /// Send a TIFF and wait for confirmation. The timeout covers the entire call.
    pub fn send_fax(
        &self,
        uri: &str,
        path: impl AsRef<Path>,
        transport: FaxTransport,
        timeout_ms: u32,
    ) -> Result<()> {
        let uri = string(uri)?;
        let path = filename(path.as_ref())?;
        let send = match transport {
            FaxTransport::G711 => ffi::bt_fax_send,
            FaxTransport::T38 => ffi::bt_fax_send_t38,
        };
        status(unsafe { send(self.handle.0, uri.as_ptr(), path.as_ptr(), timeout_ms) })
    }

    /// Answer one fax and create a new TIFF. An existing file is never overwritten.
    pub fn receive_fax(
        &self,
        path: impl AsRef<Path>,
        transport: FaxTransport,
        timeout_ms: u32,
    ) -> Result<()> {
        let path = filename(path.as_ref())?;
        let receive = match transport {
            FaxTransport::G711 => ffi::bt_fax_receive,
            FaxTransport::T38 => ffi::bt_fax_receive_t38,
        };
        status(unsafe { receive(self.handle.0, path.as_ptr(), timeout_ms) })
    }
}

/// Blocking byte stream. Drop hangs up; drain queued bytes first if needed.
/// `Read` and `Write` also work on `&Call` for concurrent full-duplex I/O.
pub struct Call {
    // Rust drops fields in declaration order: hang up before releasing the phone.
    handle: Handle,
    _phone: Phone,
}

impl Call {
    /// Number of retrains on this call.
    pub fn retrains(&self) -> Result<u64> {
        self.handle.retrains()
    }

    /// Snapshot of audio packet delivery, jitter and codec changes.
    pub fn rtp_stats(&self) -> Result<ffi::RtpStats> {
        let mut stats = ffi::RtpStats::default();
        status(unsafe { ffi::bt_call_rtp_stats(self.handle.0, &mut stats) })?;
        Ok(stats)
    }

    /// Request a new codec by SIP re-INVITE and wait for the response.
    pub fn renegotiate(&self, codec: &str, timeout_ms: u32) -> Result<()> {
        let name = string(codec)?;
        status(unsafe { ffi::bt_call_renegotiate(self.handle.0, name.as_ptr(), timeout_ms) })
    }

    /// Negotiated RTP encoding name, independent of the modem bit rate.
    pub fn audio_codec(&self) -> Result<String> {
        let mut name = [0u8; 16];
        status(unsafe {
            ffi::bt_call_codec(self.handle.0, name.as_mut_ptr().cast(), name.len() as i32)
        })?;
        let len = name.iter().position(|&b| b == 0).ok_or(Error::Io)?;
        String::from_utf8(name[..len].to_vec()).map_err(|_| Error::Io)
    }

    /// Set a deadline relative to now for pending and future reads and writes.
    /// Zero clears it.
    pub fn set_deadline(&self, timeout_ms: u32) -> Result<()> {
        status(unsafe { ffi::bt_call_deadline(self.handle.0, timeout_ms) })
    }

    /// Wait for PCM delivery and, with LAPM, acknowledgment. Zero waits indefinitely.
    pub fn drain(&self, timeout_ms: u32) -> Result<()> {
        status(unsafe { ffi::bt_call_drain(self.handle.0, timeout_ms) })
    }

    /// Send 1–256 ASCII keypad digits as negotiated RTP telephone events.
    pub fn send_dtmf(&self, keys: &str, timeout_ms: u32) -> Result<()> {
        status(unsafe {
            ffi::bt_call_send_dtmf(
                self.handle.0,
                keys.as_ptr().cast(),
                count(keys.len())?,
                timeout_ms,
            )
        })
    }

    /// Read one negotiated RTP telephone event as an ASCII byte.
    pub fn read_dtmf(&self, timeout_ms: u32) -> Result<u8> {
        Ok(check(unsafe { ffi::bt_call_read_dtmf(self.handle.0, timeout_ms) })? as u8)
    }

    /// Snapshot of LAPM frame counts and compression directions.
    pub fn link_stats(&self) -> Result<LinkStats> {
        self.handle.link_stats()
    }

    /// Negotiated transmit rate in bits per second.
    pub fn tx_bit_rate(&self) -> Result<u32> {
        Ok(check(unsafe { ffi::bt_tx_bit_rate(self.handle.0) })? as u32)
    }

    /// Negotiated receive rate in bits per second. V.23 rates are asymmetric.
    pub fn rx_bit_rate(&self) -> Result<u32> {
        Ok(check(unsafe { ffi::bt_rx_bit_rate(self.handle.0) })? as u32)
    }
}

impl Read for &Call {
    fn read(&mut self, dst: &mut [u8]) -> io::Result<usize> {
        Ok(check(unsafe {
            ffi::bt_call_read(self.handle.0, dst.as_mut_ptr(), count(dst.len())?)
        })?)
    }
}

impl Write for &Call {
    fn write(&mut self, src: &[u8]) -> io::Result<usize> {
        Ok(check(unsafe {
            ffi::bt_call_write(self.handle.0, src.as_ptr(), count(src.len())?)
        })?)
    }

    fn flush(&mut self) -> io::Result<()> {
        self.drain(0).map_err(Into::into)
    }
}

impl Read for Call {
    fn read(&mut self, dst: &mut [u8]) -> io::Result<usize> {
        (&*self).read(dst)
    }
}

impl Write for Call {
    fn write(&mut self, src: &[u8]) -> io::Result<usize> {
        (&*self).write(src)
    }

    fn flush(&mut self) -> io::Result<()> {
        (&*self).flush()
    }
}
