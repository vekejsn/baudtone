use baudtone::{
    Config, Dtmf, Error, EventKind, FaxTransport, Link, Modem, Phone, PhoneConfig, Role, Standard,
    State,
};
use std::io::{Read, Write};
use std::net::UdpSocket;
use std::thread;

#[test]
fn negotiated_fallback_and_events() -> baudtone::Result<()> {
    check_link(Standard::V22bis, Standard::V22, 1200)?;
    check_link(Standard::V32bis, Standard::V32bis, 14400)?;
    check_link(Standard::V32bis, Standard::V32bisAt12000, 12000)
}

fn check_link(calling: Standard, answering: Standard, rate: u32) -> baudtone::Result<()> {
    let config = Config {
        standard: calling,
        link: Link::V42bis,
        ..Config::default()
    };
    let caller = Modem::new(config)?;
    let answer = Modem::new(Config {
        standard: answering,
        role: Role::Answer,
        ..config
    })?;
    assert_eq!(caller.state()?, State::Idle);
    caller.start()?;
    let data = b"\0hello\xff".repeat(80);
    assert_eq!(caller.write(&data)?, data.len());
    let mut received = vec![0; data.len()];
    let mut used = 0;
    let mut pcm = [0; 160];
    for _ in 0..750 {
        caller.transmit(&mut pcm)?;
        answer.receive(&pcm)?;
        answer.transmit(&mut pcm)?;
        caller.receive(&pcm)?;
        used += answer.read(&mut received[used..])?;
        if used == data.len() {
            break;
        }
    }
    assert_eq!(used, data.len());
    assert_eq!(received, data);
    assert!(caller.carrier()?);
    assert_eq!(caller.tx_bit_rate()?, rate);
    assert_eq!(answer.rx_bit_rate()?, rate);
    assert_eq!(answer.stats()?.rx_bytes, data.len() as u64);
    assert!(caller.link_stats()?.tx_compression);
    assert!(answer.link_stats()?.rx_compression);
    assert_eq!(caller.send_break(50), Err(Error::WrongMode));
    let mut negotiated = None;
    while let Some(event) = caller.next_event()? {
        assert_eq!(event.error, None);
        if event.kind == EventKind::RateNegotiated {
            negotiated = Some(event.value);
        }
    }
    assert_eq!(negotiated, Some(f64::from(rate)));
    caller.hangup()?;
    assert_eq!(caller.write(b"x"), Err(Error::NoCarrier));
    caller.reset()?;
    assert_eq!(caller.state()?, State::Idle);
    assert_eq!(caller.stats()?.tx_samples, 0);
    Ok(())
}

#[test]
fn raw_simplex_and_queue_limits() -> baudtone::Result<()> {
    let config = Config {
        raw_bits: true,
        ..Config::default()
    };
    let tx = Modem::simplex(config)?;
    let rx = Modem::simplex(Config {
        role: Role::Answer,
        ..config
    })?;
    let bits = [0, 1, 0, 0, 1, 0, 1, 1].repeat(10);
    assert_eq!(tx.write(&[2]), Err(Error::Invalid));
    assert_eq!(tx.write(&bits)?, bits.len());
    let mut pcm = [0; 8000];
    tx.transmit(&mut pcm)?;
    rx.receive(&pcm)?;
    let mut out = [0; 512];
    let n = rx.read(&mut out)?;
    assert!(out[..n].windows(bits.len()).any(|w| w == bits));
    assert_eq!(tx.write(&[0; 9000])?, 8192);
    assert_eq!(tx.write(&[1]), Err(Error::Full));
    Ok(())
}

#[test]
fn tones_across_partial_blocks() -> baudtone::Result<()> {
    let dtmf = Dtmf::new(0, 0, 0, 0.0)?;
    dtmf.queue("55#a")?;
    let mut pcm = [0; 173];
    let mut digits = [0; 2];
    let mut got = Vec::new();
    assert_eq!(dtmf.detect(&pcm, &mut digits[..1]), Err(Error::Invalid));
    loop {
        let n = dtmf.generate(&mut pcm)?;
        if n == 0 {
            break;
        }
        let len = dtmf.detect(&pcm[..n], &mut digits)?;
        got.extend_from_slice(&digits[..len]);
    }
    assert_eq!(got, b"55#A");
    Ok(())
}

#[test]
fn sip_stream_keeps_phones_alive() -> Result<(), Box<dyn std::error::Error>> {
    let port = UdpSocket::bind("127.0.0.1:0")?.local_addr()?.port();
    let server = Phone::new(PhoneConfig {
        port,
        jitter_ms: 40,
        ..PhoneConfig::default()
    })?;
    let config = Config {
        standard: Standard::Auto,
        link: Link::V42bis,
        carrier_loss_ms: 250,
        ..Config::default()
    };
    let incoming = thread::spawn(move || server.accept(config, 15000));
    let uri = format!("sip:modem@127.0.0.1:{port}");
    let caller = Config {
        max_rate: 2400,
        ..config
    };
    let mut a =
        Phone::with_codecs(PhoneConfig::default(), "G722,PCMU")?.dial(&uri, caller, 15000)?;
    let mut b = incoming.join().unwrap()?;
    assert_eq!(a.audio_codec()?, "PCMU");
    assert_eq!(b.audio_codec()?, "PCMU");
    a.set_deadline(5000)?;
    b.set_deadline(5000)?;
    assert_eq!(a.tx_bit_rate()?, b.rx_bit_rate()?);
    assert_eq!(a.tx_bit_rate()?, 2400);
    assert!(a.link_stats()?.tx_compression);
    a.write_all(b"hello\0\xff")?;
    a.send_dtmf("#", 2000)?;
    assert_eq!(b.read_dtmf(2000)?, b'#');
    a.drain(3000)?;
    let mut got = [0; 7];
    b.read_exact(&mut got)?;
    assert_eq!(&got, b"hello\0\xff");
    assert!(a.rtp_stats()?.sent > 0 && b.rtp_stats()?.received > 0);
    assert_eq!(a.retrains()?, 0);
    assert!(a.renegotiate("PCMA", 2000).is_err());
    assert_eq!(a.audio_codec()?, "PCMU");
    Ok(())
}

#[test]
fn fax_preserves_existing_files_and_rejects_nul() -> Result<(), Box<dyn std::error::Error>> {
    let phone = Phone::new(PhoneConfig::default())?;
    let dir = std::env::temp_dir().join(format!("baudtone-fax-{}", std::process::id()));
    std::fs::create_dir(&dir)?;
    let path = dir.join("existing.tiff");
    std::fs::write(&path, b"not a TIFF")?;
    for transport in [FaxTransport::G711, FaxTransport::T38] {
        let uri = "sip:fax@127.0.0.1:15070";
        assert_eq!(
            phone.send_fax(uri, &path, transport, 100),
            Err(Error::Invalid)
        );
        assert_eq!(phone.receive_fax(&path, transport, 100), Err(Error::Io));
        assert_eq!(
            phone.receive_fax("fax\0.tif", transport, 100),
            Err(Error::Invalid)
        );
        assert_eq!(std::fs::read(&path)?, b"not a TIFF");
    }
    std::fs::remove_file(path)?;
    std::fs::remove_dir(dir)?;
    Ok(())
}
