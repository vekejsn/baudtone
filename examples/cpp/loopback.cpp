#include "baudtone.hpp"
#include <cassert>

int main() {
    baudtone::Modem caller;
    auto cfg = bt_default_config();
    cfg.role = BT_ANSWER;
    baudtone::Modem receiver(cfg);
    auto answer = std::move(receiver);
    uint8_t data = 0x5a, decoded = 0;
    int16_t pcm[2000];
    assert(caller.write(&data, 1) == 1);
    caller.transmit(pcm, 2000);
    answer.receive(pcm, 2000);
    assert(answer.carrier() && answer.read(&decoded, 1) == 1 && data == decoded);
    baudtone::DTMF tones;
    tones.queue("#");
    char keys[16];
    int n = tones.generate(pcm, 2000);
    assert(tones.detect(pcm, n, keys, sizeof keys) == 1 && keys[0] == '#');

    cfg.standard = BT_AUTO;
    cfg.role = BT_ORIGINATE;
    baudtone::Modem tx(cfg, false, BT_V42BIS);
    cfg.role = BT_ANSWER;
    bt_line_options_t line{2400, 250};
    baudtone::Modem rx(cfg, false, BT_V42BIS, line);
    int16_t reply[160];
    for (int i = 0; i < 750 && (!tx.carrier() || !rx.carrier()); ++i) {
        tx.transmit(pcm, 160);
        rx.transmit(reply, 160);
        rx.receive(pcm, 160);
        tx.receive(reply, 160);
    }
    assert(tx.carrier() && rx.carrier());
    assert(tx.tx_bit_rate() == 2400 && rx.rx_bit_rate() == 2400);
}
