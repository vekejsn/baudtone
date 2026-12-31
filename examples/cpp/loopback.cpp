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
}
