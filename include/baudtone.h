#ifndef BAUDTONE_H
#define BAUDTONE_H
#include <stdint.h>
#ifdef __cplusplus
extern "C" {
#endif

#define BT_ABI_VERSION 1
typedef uint64_t bt_handle_t;
enum { BT_V21=1, BT_V23=2, BT_BELL103=3, BT_V22=4, BT_BELL212A=5, BT_V22BIS=6,
       BT_V32=7, BT_V32_4800=8, BT_V32BIS=9, BT_V32BIS_12000=10,
       BT_V32BIS_9600=11, BT_V32BIS_7200=12, BT_V32BIS_4800=13 };
enum { BT_ORIGINATE=0, BT_ANSWER=1 };
enum { BT_NONE=0, BT_EVEN=1, BT_ODD=2 };
enum { BT_LINK_OFF=0, BT_V42=1, BT_V42BIS=2 };
/* OR into the link argument of create/dial/accept_link for V.32bis. */
enum { BT_AUTO_RETRAIN=0x100 };
enum { BT_IDLE, BT_ORIGINATING, BT_ANSWERING, BT_HANDSHAKE, BT_TRAINING,
       BT_CONNECTED, BT_DISCONNECTED, BT_CLOSED };
enum { BT_CARRIER_DETECTED=1, BT_CARRIER_LOST, BT_TRAINING_STARTED,
       BT_TRAINING_COMPLETED, BT_TRAINING_FAILED, BT_CONNECTION_ESTABLISHED,
       BT_FRAMING_ERROR, BT_PARITY_ERROR, BT_BUFFER_OVERFLOW, BT_BREAK,
       BT_ANSWER_TONE, BT_RATE_NEGOTIATED, BT_LINK_ESTABLISHED, BT_LINK_FAILED };
enum { BT_OK=0, BT_INVALID=-1, BT_BAD_HANDLE=-2, BT_NO_CARRIER=-3,
       BT_TIMEOUT=-4, BT_FULL=-5, BT_WRONG_MODE=-6, BT_IO=-7 };
typedef struct {
    uint32_t abi, standard, role, sample_rate;
    uint32_t data_bits, parity, stop_bits, reverse_channels, raw_bits;
    uint32_t wait_carrier, immediate, lead_ms, timeout_ms, delay_ms, answer_tone_ms;
    double tx_level_dbm0, threshold_dbm0;
} bt_config_t;
typedef struct {
    uint64_t rx_bytes, tx_bytes, rx_bits, tx_bits, rx_samples, tx_samples;
    uint64_t framing_errors, parity_errors, breaks, overflows, dropped_events;
    double carrier_frequency, signal_level_dbm0, timing_error;
} bt_stats_t;
typedef struct {
    uint64_t tx_frames, rx_frames, bad_frames, retransmissions;
    uint64_t tx_octets, rx_octets;
    uint32_t tx_compression, rx_compression;
} bt_link_stats_t;
typedef struct {
    uint64_t received, sent, reordered, late, duplicates, dropped, missing_samples;
    uint64_t jitter_ns, codec_changes, switch_failures;
    double clock_drift_ppm;
} bt_rtp_stats_t;
typedef struct {
    uint64_t sample_index;
    double value;
    int32_t type, error;
} bt_event_t;

/* Count arguments are numbers of elements, not byte sizes. No buffer is
   retained. Negative return values are errors. Destroy each handle once. */
#ifndef BT_IMPLEMENTATION
uint32_t bt_abi_version(void);
bt_config_t bt_default_config(void);
int32_t bt_create(const bt_config_t *config, bt_handle_t *out);
int32_t bt_create_link(const bt_config_t *config, uint32_t link, bt_handle_t *out);
/* One-way recordings: skip the DPSK exchange but retain lead_ms of marks. */
int32_t bt_create_simplex(const bt_config_t *config, bt_handle_t *out);
int32_t bt_destroy(bt_handle_t modem);
int32_t bt_reset(bt_handle_t modem);
int32_t bt_start(bt_handle_t modem);
int32_t bt_hangup(bt_handle_t modem);
int32_t bt_carrier(bt_handle_t modem);
int32_t bt_state(bt_handle_t modem);
/* Actual line rates (0 before acquisition), for modem or SIP call handles. */
int32_t bt_tx_bit_rate(bt_handle_t handle);
int32_t bt_rx_bit_rate(bt_handle_t handle);
int32_t bt_retrains(bt_handle_t handle, uint64_t *out);
int32_t bt_receive(bt_handle_t modem, const int16_t *pcm, int32_t count);
int32_t bt_transmit(bt_handle_t modem, int16_t *pcm, int32_t count);
/* Data functions return the number accepted/copied. Bits are one per byte. */
int32_t bt_write(bt_handle_t modem, const uint8_t *src, int32_t count);
int32_t bt_read(bt_handle_t modem, uint8_t *dst, int32_t count);
int32_t bt_write_bits(bt_handle_t modem, const uint8_t *src, int32_t count);
int32_t bt_read_bits(bt_handle_t modem, uint8_t *dst, int32_t count);
int32_t bt_send_break(bt_handle_t modem, uint32_t ms);
int32_t bt_stats(bt_handle_t modem, bt_stats_t *out);
int32_t bt_link_stats(bt_handle_t handle, bt_link_stats_t *out);
/* Returns 1 for an event, 0 for an empty queue. */
int32_t bt_next_event(bt_handle_t modem, bt_event_t *out);

/* In-band DTMF. Use bt_destroy to release the handle. Zero selects
   defaults (8000 Hz, 100 ms tone, 70 ms gap, -10 dBm0 per component). */
int32_t bt_dtmf_create(uint32_t rate, uint32_t tone_ms, uint32_t gap_ms,
                       double level_dbm0, bt_handle_t *out);
int32_t bt_dtmf_queue(bt_handle_t dtmf, const char *keys, int32_t count);
/* Returns generated length including gaps; unused suffix is zero-filled. */
int32_t bt_dtmf_generate(bt_handle_t dtmf, int16_t *pcm, int32_t count);
/* Returns digit count, no trailing NUL. Provide at least 1 + count/160 bytes. */
int32_t bt_dtmf_detect(bt_handle_t dtmf, const int16_t *pcm, int32_t count,
                       char *digits, int32_t capacity);

/* UDP SIP endpoint. Strings are NUL-terminated. Prefer PCMA (0) or PCMU (1).
   Dial/accept return connected call handles. Use bt_destroy for all handles.
   Timeout 0 waits indefinitely. Deadlines apply to subsequent reads/writes. */
int32_t bt_phone_create(const char *bind_ip, uint16_t port, const char *username,
                        const char *password, uint32_t mulaw, bt_handle_t *out);
/* Ordered comma-separated allowlist, e.g. "PCMA,PCMU,G726-40,G722". */
int32_t bt_phone_create_codecs(const char *bind_ip, uint16_t port, const char *username,
                               const char *password, const char *codecs, bt_handle_t *out);
/* NULL codecs selects PCMA then PCMU. Jitter buffer: 0 (off) to 200 ms. */
int32_t bt_phone_create_media(const char *bind_ip, uint16_t port, const char *username,
                              const char *password, const char *codecs, uint32_t jitter_ms,
                              uint32_t auto_g711, bt_handle_t *out);
/* Destroy registration to unregister. Zero expiry requests one hour; zero keepalive disables OPTIONS. */
int32_t bt_register(bt_handle_t phone, const char *uri, uint32_t expiry_s,
                    uint32_t keepalive_s, uint32_t timeout_ms, bt_handle_t *registration);
int32_t bt_registration_done(bt_handle_t registration);
int32_t bt_call_rtp_stats(bt_handle_t call, bt_rtp_stats_t *out);
int32_t bt_call_renegotiate(bt_handle_t call, const char *codec, uint32_t timeout_ms);
/* Negotiated RTP encoding name, including a terminating NUL. Allow 16 bytes. */
int32_t bt_call_codec(bt_handle_t call, char *dst, int32_t capacity);
/* Blocking Group 3 fax over G.711. Timeout covers the entire call.
   The receiver answers once and creates a new, non-overwriting TIFF. */
int32_t bt_fax_send(bt_handle_t phone, const char *uri, const char *path, uint32_t timeout_ms);
int32_t bt_fax_receive(bt_handle_t phone, const char *path, uint32_t timeout_ms);
/* Direct SIP image/UDPTL offer, transferred TCF and T.38 redundancy. */
int32_t bt_fax_send_t38(bt_handle_t phone, const char *uri, const char *path, uint32_t timeout_ms);
int32_t bt_fax_receive_t38(bt_handle_t phone, const char *path, uint32_t timeout_ms);
int32_t bt_dial(bt_handle_t phone, const char *uri, const bt_config_t *config,
                uint32_t timeout_ms, bt_handle_t *out);
int32_t bt_accept(bt_handle_t phone, const bt_config_t *config,
                  uint32_t timeout_ms, bt_handle_t *out);
int32_t bt_dial_link(bt_handle_t phone, const char *uri, const bt_config_t *config,
                     uint32_t link, uint32_t timeout_ms, bt_handle_t *out);
int32_t bt_accept_link(bt_handle_t phone, const bt_config_t *config,
                       uint32_t link, uint32_t timeout_ms, bt_handle_t *out);
int32_t bt_call_deadline(bt_handle_t call, uint32_t timeout_ms);
int32_t bt_call_drain(bt_handle_t call, uint32_t timeout_ms);
/* Negotiated RTP telephone events. Read returns one ASCII character. */
int32_t bt_call_send_dtmf(bt_handle_t call, const char *keys, int32_t count, uint32_t timeout_ms);
int32_t bt_call_read_dtmf(bt_handle_t call, uint32_t timeout_ms);
int32_t bt_call_read(bt_handle_t call, uint8_t *dst, int32_t count);
int32_t bt_call_write(bt_handle_t call, const uint8_t *src, int32_t count);
#endif
#ifdef __cplusplus
}
#endif
#endif
