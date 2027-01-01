#include "baudtone.h"
#include <assert.h>
#include <string.h>

int main(void) {
    assert(bt_abi_version() == BT_ABI_VERSION);
    bt_config_t config = bt_default_config();
    config.standard = BT_BELL103;
    bt_handle_t a, b;
    assert(bt_create(&config, &a) == BT_OK);
    config.role = BT_ANSWER;
    assert(bt_create(&config, &b) == BT_OK);
    const uint8_t data[] = {0, 255, 'A', 'T'};
    assert(bt_write(a, data, sizeof(data)) == sizeof(data));
    int16_t pcm[160];
    for (int i = 0; i < 20; i++) {
        assert(bt_transmit(a, pcm, 160) == BT_OK);
        assert(bt_receive(b, pcm, 160) == BT_OK);
    }
    uint8_t out[4];
    assert(bt_read(b, out, sizeof(out)) == sizeof(out));
    assert(memcmp(out, data, sizeof(out)) == 0);
    assert(bt_destroy(a) == BT_OK);
    assert(bt_destroy(a) == BT_BAD_HANDLE);
    assert(bt_destroy(b) == BT_OK);

    /* A default V.8 caller and a rate-limited answerer share the same ABI. */
    config = bt_default_config();
    config.standard = BT_AUTO;
    assert(bt_create_link(&config, BT_V42BIS, &a) == BT_OK);
    config.role = BT_ANSWER;
    bt_line_options_t line = {.max_rate = 2400, .carrier_loss_ms = 250};
    assert(bt_create_ex(&config, BT_V42BIS, &line, &b) == BT_OK);
    int16_t reply[160];
    for (int i = 0; i < 750 && (!bt_carrier(a) || !bt_carrier(b)); i++) {
        assert(bt_transmit(a, pcm, 160) == BT_OK);
        assert(bt_transmit(b, reply, 160) == BT_OK);
        assert(bt_receive(b, pcm, 160) == BT_OK);
        assert(bt_receive(a, reply, 160) == BT_OK);
    }
    assert(bt_carrier(a) == 1 && bt_carrier(b) == 1);
    assert(bt_tx_bit_rate(a) == 2400 && bt_rx_bit_rate(b) == 2400);
    assert(bt_destroy(a) == BT_OK);
    assert(bt_destroy(b) == BT_OK);
    return 0;
}
