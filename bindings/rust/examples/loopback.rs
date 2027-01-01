use baudtone::{Config, Error, Link, Modem, Result, Role, Standard};

fn main() -> Result<()> {
    let config = Config {
        standard: Standard::Auto,
        carrier_loss_ms: 250,
        link: Link::V42bis,
        ..Config::default()
    };
    let caller = Modem::new(config)?;
    let answer = Modem::new(Config {
        role: Role::Answer,
        max_rate: 2400,
        ..config
    })?;
    let message = [0x00, 0x41, 0xff];
    let mut received = [0; 3];
    let mut used = 0;
    assert_eq!(caller.write(&message)?, message.len());

    // Both endpoints need a continuous clock for training and LAPM.
    let mut forward = [0; 160];
    let mut reverse = [0; 160];
    for _ in 0..500 {
        caller.transmit(&mut forward)?;
        answer.transmit(&mut reverse)?;
        answer.receive(&forward)?;
        caller.receive(&reverse)?;
        used += answer.read(&mut received[used..])?;
        if used == message.len() {
            assert_eq!(received, message);
            assert_eq!(answer.rx_bit_rate()?, 2400);
            assert!(answer.link_stats()?.rx_compression);
            println!(
                "{:02x}{:02x}{:02x} at {} bps",
                received[0],
                received[1],
                received[2],
                answer.rx_bit_rate()?
            );
            return Ok(());
        }
    }
    Err(Error::Timeout)
}
