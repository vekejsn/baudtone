/** @file
 * BaudTone C ABI for PCM, SIP and fax.
 *
 * Initialize configuration with bt_default_config(). Constructors return
 * BT_OK and write an owned handle on success. Destroy each handle exactly
 * once, after its users finish. Keep the phone alive for its calls and
 * registration. A call supports concurrent reading and writing.
 *
 * Signed results below zero are errors. Unless a count or other value is
 * specified, success is BT_OK. Counts refer to elements, not buffer sizes
 * in bytes. Buffers are borrowed only during the call. Strings without a
 * count are NUL-terminated. SIP timeout_ms values of zero wait indefinitely
 * except for bt_call_deadline(), where zero clears the deadline.
 */
#ifndef BAUDTONE_H
#define BAUDTONE_H
#include <stdint.h>
#ifdef __cplusplus
extern "C" {
#endif

#define BT_ABI_VERSION 1
/** Opaque resource identifier. Release with bt_destroy(). */
typedef uint64_t bt_handle_t;
/** Modem profile. BT_AUTO negotiates V.8 on duplex 8000 Hz audio. */
enum { BT_V21=1, BT_V23=2, BT_BELL103=3, BT_V22=4, BT_BELL212A=5, BT_V22BIS=6,
       BT_V32=7, BT_V32_4800=8, BT_V32BIS=9, BT_V32BIS_12000=10,
       BT_V32BIS_9600=11, BT_V32BIS_7200=12, BT_V32BIS_4800=13, BT_AUTO=14 };
enum { BT_ORIGINATE=0, BT_ANSWER=1 };
enum { BT_NONE=0, BT_EVEN=1, BT_ODD=2 };
enum { BT_LINK_OFF=0, BT_V42=1, BT_V42BIS=2 };
/** OR into the link argument of create/dial/accept_link for V.32bis. */
enum { BT_AUTO_RETRAIN=0x100 };
enum { BT_IDLE, BT_ORIGINATING, BT_ANSWERING, BT_HANDSHAKE, BT_TRAINING,
       BT_CONNECTED, BT_DISCONNECTED, BT_CLOSED };
enum { BT_CARRIER_DETECTED=1, BT_CARRIER_LOST, BT_TRAINING_STARTED,
       BT_TRAINING_COMPLETED, BT_TRAINING_FAILED, BT_CONNECTION_ESTABLISHED,
       BT_FRAMING_ERROR, BT_PARITY_ERROR, BT_BUFFER_OVERFLOW, BT_BREAK,
       BT_ANSWER_TONE, BT_RATE_NEGOTIATED, BT_LINK_ESTABLISHED, BT_LINK_FAILED,
       BT_STANDARD_SELECTED };
/** Status codes. BT_FULL means retry after draining the queue. */
enum { BT_OK=0, BT_INVALID=-1, BT_BAD_HANDLE=-2, BT_NO_CARRIER=-3,
       BT_TIMEOUT=-4, BT_FULL=-5, BT_WRONG_MODE=-6, BT_IO=-7 };
/** Modem settings. Use 0 or 1 for flags. Times are milliseconds.
 * raw_bits selects one bit per byte. reverse_channels applies only to V.23.
 * The SIP helpers choose the role. For PCM set opposite roles on the peers.
 */
typedef struct {
    uint32_t abi, standard, role, sample_rate;
    uint32_t data_bits, parity, stop_bits, reverse_channels, raw_bits;
    uint32_t wait_carrier, immediate, lead_ms, timeout_ms, delay_ms, answer_tone_ms;
    double tx_level_dbm0, threshold_dbm0;
} bt_config_t;
/** Optional per-line settings for the _ex constructors. NULL or zero fields
 * keep the ABI v1 defaults. The options are copied during setup.
 */
typedef struct {
    /** BT_AUTO only: 1200, 2400, 4800, 7200, 9600, 12000 or 14400 bit/s.
     * Zero leaves the profile unchanged. Lower families remain available.
     */
    uint32_t max_rate;
    /** Time below the carrier threshold before disconnect, 1–3600000 ms.
     * Zero selects the library default of 60 ms.
     */
    uint32_t carrier_loss_ms;
} bt_line_options_t;
/** PCM counters and receiver measurements since creation or reset. */
typedef struct {
    uint64_t rx_bytes, tx_bytes, rx_bits, tx_bits, rx_samples, tx_samples;
    uint64_t framing_errors, parity_errors, breaks, overflows, dropped_events;
    double carrier_frequency, signal_level_dbm0, timing_error;
} bt_stats_t;
/** LAPM counters and negotiated compression flags by direction. */
typedef struct {
    uint64_t tx_frames, rx_frames, bad_frames, retransmissions;
    uint64_t tx_octets, rx_octets;
    uint32_t tx_compression, rx_compression;
} bt_link_stats_t;
/** RTP audio statistics. Missing samples use an 8 kHz clock, jitter is in ns. */
typedef struct {
    uint64_t received, sent, reordered, late, duplicates, dropped, missing_samples;
    uint64_t jitter_ns, codec_changes, switch_failures;
    double clock_drift_ppm;
} bt_rtp_stats_t;
/** Event at a receive sample index. BT_STANDARD_SELECTED carries the profile in value. */
typedef struct {
    uint64_t sample_index;
    double value;
    int32_t type, error;
} bt_event_t;

#ifndef BT_IMPLEMENTATION
/** Compare the loaded library's ABI with BT_ABI_VERSION before creating handles. */
uint32_t bt_abi_version(void);
/** Return a V.21 caller configuration with 8000 Hz mono PCM and 8N1 framing. */
bt_config_t bt_default_config(void);
/** Create a nonblocking, sample-driven modem without LAPM. */
int32_t bt_create(const bt_config_t *config, bt_handle_t *out);
/** Select BT_LINK_OFF, BT_V42 (require LAPM) or BT_V42BIS (also offer compression).
 * LAPM needs duplex 8N1 byte mode. Optionally add BT_AUTO_RETRAIN.
 */
int32_t bt_create_link(const bt_config_t *config, uint32_t link, bt_handle_t *out);
/** Like bt_create_link() with optional rate and carrier-loss settings. */
int32_t bt_create_ex(const bt_config_t *config, uint32_t link,
                     const bt_line_options_t *options, bt_handle_t *out);
/** One-way recordings: skip the DPSK exchange but retain lead_ms of marks. */
int32_t bt_create_simplex(const bt_config_t *config, bt_handle_t *out);
/** Like bt_create_simplex() with a carrier-loss timer. Leave max_rate zero. */
int32_t bt_create_simplex_ex(const bt_config_t *config, const bt_line_options_t *options,
                             bt_handle_t *out);
/** Close any owned handle. Drain queued call data first if delivery matters. */
int32_t bt_destroy(bt_handle_t modem);
/** Return to idle with the same configuration. Discard all queues and counters. */
int32_t bt_reset(bt_handle_t modem);
/** Start explicitly. PCM transfers and data writes also start an idle modem. */
int32_t bt_start(bt_handle_t modem);
/** Disconnect a PCM modem. Read buffered input before resetting it. */
int32_t bt_hangup(bt_handle_t modem);
/** Return 1 when connected or 0 while offline or training. */
int32_t bt_carrier(bt_handle_t modem);
/** Return the current modem state, e.g. BT_TRAINING or BT_CONNECTED. */
int32_t bt_state(bt_handle_t modem);
/** Return modem or call transmit bit/s, zero before acquisition. */
int32_t bt_tx_bit_rate(bt_handle_t handle);
/** Return modem or call receive bit/s, zero before acquisition. */
int32_t bt_rx_bit_rate(bt_handle_t handle);
/** Store the retrain count for a modem or connected call. */
int32_t bt_retrains(bt_handle_t handle, uint64_t *out);
/** Decode count signed mono samples. Supply both PCM directions during training. */
int32_t bt_receive(bt_handle_t modem, const int16_t *pcm, int32_t count);
/** Fill pcm with count signed mono samples at the configured sample rate. */
int32_t bt_transmit(bt_handle_t modem, int16_t *pcm, int32_t count);
/** Return the byte count queued. Retry a short write's suffix after transmitting. */
int32_t bt_write(bt_handle_t modem, const uint8_t *src, int32_t count);
/** Copy up to count available bytes. Return the number copied, zero if empty. */
int32_t bt_read(bt_handle_t modem, uint8_t *dst, int32_t count);
/** In raw mode queue one bit (0 or 1) per byte. Return the number accepted. */
int32_t bt_write_bits(bt_handle_t modem, const uint8_t *src, int32_t count);
/** In raw mode return the number of bits copied to dst, one bit per byte. */
int32_t bt_read_bits(bt_handle_t modem, uint8_t *dst, int32_t count);
/** Queue a serial BREAK of 1–3600000 ms. Raw mode and LAPM return BT_WRONG_MODE. */
int32_t bt_send_break(bt_handle_t modem, uint32_t ms);
/** Snapshot PCM statistics without clearing counters. */
int32_t bt_stats(bt_handle_t modem, bt_stats_t *out);
/** Snapshot LAPM statistics for a modem or connected call. */
int32_t bt_link_stats(bt_handle_t handle, bt_link_stats_t *out);
/** Remove the oldest event. Return 1 for an event, 0 for an empty queue. */
int32_t bt_next_event(bt_handle_t modem, bt_event_t *out);

/** In-band DTMF. Use bt_destroy to release the handle. Zero selects
   defaults (8000 Hz, 100 ms tone, 70 ms gap, -10 dBm0 per component). */
int32_t bt_dtmf_create(uint32_t rate, uint32_t tone_ms, uint32_t gap_ms,
                       double level_dbm0, bt_handle_t *out);
/** Queue count ASCII keypad digits. Return BT_FULL for insufficient space. */
int32_t bt_dtmf_queue(bt_handle_t dtmf, const char *keys, int32_t count);
/** Return generated length including gaps. Zero-fill the unused suffix. */
int32_t bt_dtmf_generate(bt_handle_t dtmf, int16_t *pcm, int32_t count);
/** Return digit count, no trailing NUL. Provide at least 1 + count/160 bytes. */
int32_t bt_dtmf_detect(bt_handle_t dtmf, const int16_t *pcm, int32_t count,
                       char *digits, int32_t capacity);

/** Bind a UDP SIP endpoint. Port 0 selects a free port. Set mulaw to 0
 * to prefer PCMA or 1 to prefer PCMU. Empty credentials allow local calls.
 */
int32_t bt_phone_create(const char *bind_ip, uint16_t port, const char *username,
                        const char *password, uint32_t mulaw, bt_handle_t *out);
/** Create a phone with an ordered codec list, e.g. "PCMA,PCMU,G726-40,G722". */
int32_t bt_phone_create_codecs(const char *bind_ip, uint16_t port, const char *username,
                               const char *password, const char *codecs, bt_handle_t *out);
/** Create a phone with 0 (off) to 200 ms jitter buffering. NULL codecs
 * selects PCMA then PCMU. Set auto_g711 to 1 to switch on modem or fax tones.
 */
int32_t bt_phone_create_media(const char *bind_ip, uint16_t port, const char *username,
                              const char *password, const char *codecs, uint32_t jitter_ms,
                              uint32_t auto_g711, bt_handle_t *out);
/** Register and refresh a contact until destroyed. Zero expiry requests one hour.
 * Zero keepalive disables OPTIONS. The timeout covers initial registration.
 */
int32_t bt_register(bt_handle_t phone, const char *uri, uint32_t expiry_s,
                    uint32_t keepalive_s, uint32_t timeout_ms, bt_handle_t *registration);
/** Return 1 if refresh stopped, 0 if active. Destroy to retrieve a terminal error. */
int32_t bt_registration_done(bt_handle_t registration);
/** Snapshot RTP audio statistics for this call. */
int32_t bt_call_rtp_stats(bt_handle_t call, bt_rtp_stats_t *out);
/** Request a codec change by SIP re-INVITE and wait for the response. */
int32_t bt_call_renegotiate(bt_handle_t call, const char *codec, uint32_t timeout_ms);
/** Copy the negotiated RTP encoding name, including a terminating NUL. Allow 16 bytes. */
int32_t bt_call_codec(bt_handle_t call, char *dst, int32_t capacity);
/** Send a TIFF over G.711 and wait for confirmation. Fax timeouts cover the entire call. */
int32_t bt_fax_send(bt_handle_t phone, const char *uri, const char *path, uint32_t timeout_ms);
/** Answer one G.711 fax and write a new TIFF. Existing files are not overwritten. */
int32_t bt_fax_receive(bt_handle_t phone, const char *path, uint32_t timeout_ms);
/** Send a TIFF using a direct T.38 image/UDPTL offer and wait for confirmation. */
int32_t bt_fax_send_t38(bt_handle_t phone, const char *uri, const char *path, uint32_t timeout_ms);
/** Answer one direct T.38 call and create a new TIFF without overwriting. */
int32_t bt_fax_receive_t38(bt_handle_t phone, const char *path, uint32_t timeout_ms);
/** Dial a SIP URI and return a trained call handle. Timeout covers setup only. */
int32_t bt_dial(bt_handle_t phone, const char *uri, const bt_config_t *config,
                uint32_t timeout_ms, bt_handle_t *out);
/** Wait for an incoming call and training. Store the connected handle in out. */
int32_t bt_accept(bt_handle_t phone, const bt_config_t *config,
                  uint32_t timeout_ms, bt_handle_t *out);
/** Like bt_dial() with the link flags of bt_create_link(). Wait for link setup too. */
int32_t bt_dial_link(bt_handle_t phone, const char *uri, const bt_config_t *config,
                     uint32_t link, uint32_t timeout_ms, bt_handle_t *out);
/** Like bt_accept() with the link flags of bt_create_link(). Wait for link setup too. */
int32_t bt_accept_link(bt_handle_t phone, const bt_config_t *config,
                       uint32_t link, uint32_t timeout_ms, bt_handle_t *out);
/** Like bt_dial_link() with per-call rate and carrier-loss settings. */
int32_t bt_dial_ex(bt_handle_t phone, const char *uri, const bt_config_t *config,
                   uint32_t link, const bt_line_options_t *options, uint32_t timeout_ms,
                   bt_handle_t *out);
/** Like bt_accept_link() with per-call rate and carrier-loss settings. */
int32_t bt_accept_ex(bt_handle_t phone, const bt_config_t *config, uint32_t link,
                     const bt_line_options_t *options, uint32_t timeout_ms, bt_handle_t *out);
/** Set a deadline relative to now for pending and future reads and writes. Zero clears it. */
int32_t bt_call_deadline(bt_handle_t call, uint32_t timeout_ms);
/** Wait for PCM delivery and, with LAPM, peer link acknowledgment. */
int32_t bt_call_drain(bt_handle_t call, uint32_t timeout_ms);
/** Send 1–256 ASCII keys as negotiated RTP telephone events. */
int32_t bt_call_send_dtmf(bt_handle_t call, const char *keys, int32_t count, uint32_t timeout_ms);
/** Wait for an RTP telephone event and return its ASCII key code. */
int32_t bt_call_read_dtmf(bt_handle_t call, uint32_t timeout_ms);
/** Block for data and return bytes copied, possibly fewer than count. Zero indicates EOF for positive count. */
int32_t bt_call_read(bt_handle_t call, uint8_t *dst, int32_t count);
/** Block for queue space and return bytes accepted. Check for short writes. */
int32_t bt_call_write(bt_handle_t call, const uint8_t *src, int32_t count);
#endif
#ifdef __cplusplus
}
#endif
#endif
