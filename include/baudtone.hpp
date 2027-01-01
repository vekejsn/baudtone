#pragma once
#include "baudtone.h"
#include <stdexcept>
#include <string>
#include <utility>

/** C++14 wrappers for the C ABI. Resources are move-only and close on
 * destruction. Native errors throw std::runtime_error with the ABI code.
 * Buffer lengths count elements. A zero SIP timeout waits indefinitely.
 */
namespace baudtone {
/// Owns one native handle. Derived objects release it on destruction.
class Resource {
protected:
    bt_handle_t handle_ = 0;
    static int check(int result) {
        if (result < 0)
            throw std::runtime_error("BaudTone error " + std::to_string(result));
        return result;
    }
    Resource() = default;
    static const char *text(const std::string& value) {
        if (value.find('\0') != std::string::npos) throw std::invalid_argument("embedded NUL");
        return value.c_str();
    }
    ~Resource() { if (handle_) bt_destroy(handle_); }
    Resource(const Resource&) = delete;
    Resource& operator=(const Resource&) = delete;
    Resource(Resource&& other) noexcept : handle_(std::exchange(other.handle_, 0)) {}
    Resource& operator=(Resource&& other) noexcept {
        std::swap(handle_, other.handle_);
        return *this;
    }
public:
    /// Borrow the handle for a C operation. Never destroy the borrowed handle.
    bt_handle_t native_handle() const noexcept { return handle_; }
};

/// Negotiated rates and error correction for a Modem or Call.
class Line : public Resource {
public:
    /// Number of retrains recorded on this line.
    uint64_t retrains() const {
        uint64_t count;
        check(bt_retrains(handle_, &count));
        return count;
    }
    /// Transmit bit/s, zero before carrier acquisition.
    int tx_bit_rate() const { return check(bt_tx_bit_rate(handle_)); }
    /// Receive bit/s, which may differ from the transmit rate.
    int rx_bit_rate() const { return check(bt_rx_bit_rate(handle_)); }
    /// Snapshot of LAPM counters and V.42bis compression flags.
    bt_link_stats_t link_stats() const {
        bt_link_stats_t stats{};
        check(bt_link_stats(handle_, &stats));
        return stats;
    }
};

/// Nonblocking PCM modem. Drive both sample directions for duplex calls.
class Modem : public Line {
public:
    /// Start from bt_default_config(). Set standard to BT_AUTO for V.8.
    /// Pass bt_line_options_t{2400, 250} to cap Auto at 2400 bit/s and allow 250 ms carrier loss.
    /// Simplex recordings require a fixed recording profile and no link flags.
    explicit Modem(bt_config_t config = bt_default_config(), bool simplex = false,
                   uint32_t link = BT_LINK_OFF, bt_line_options_t options = {}) {
        if (simplex && link) throw std::invalid_argument("LAPM needs full duplex");
        check(simplex ? bt_create_simplex_ex(&config, &options, &handle_) :
                        bt_create_ex(&config, link, &options, &handle_));
    }
    /// Decode n signed mono samples.
    void receive(const int16_t *p, int32_t n) { check(bt_receive(handle_, p, n)); }
    /// Fill p with n outgoing samples, including training or idle audio.
    void transmit(int16_t *p, int32_t n) { check(bt_transmit(handle_, p, n)); }
    /// Return bytes queued. Retry the suffix after a short write.
    int write(const uint8_t *p, int32_t n) { return check(bt_write(handle_, p, n)); }
    /// Return bytes copied to p, zero when the receive queue is empty.
    int read(uint8_t *p, int32_t n) { return check(bt_read(handle_, p, n)); }
    /// True after training and any required link setup.
    bool carrier() const { return check(bt_carrier(handle_)) != 0; }
    /// Clear the session and queues while keeping configuration.
    void reset() { check(bt_reset(handle_)); }
};

/// Blocking SIP byte stream. One reader and one writer can run concurrently.
class Call : public Line {
    friend class SIP;
    Call() = default;
public:
    /// Current RTP encoding name, independent of the modem bit rate.
    std::string audio_codec() const {
        char name[16];
        check(bt_call_codec(handle_, name, sizeof name));
        return name;
    }
    /// Snapshot of packet delivery, jitter, drift and codec changes.
    bt_rtp_stats_t rtp_stats() const {
        bt_rtp_stats_t stats{};
        check(bt_call_rtp_stats(handle_, &stats));
        return stats;
    }
    /// Request a new codec by name and wait up to ms milliseconds.
    void renegotiate(const std::string& name, uint32_t ms = 5000) {
        check(bt_call_renegotiate(handle_, text(name), ms));
    }
    /// Block for queue space and return the number of bytes accepted.
    int write(const uint8_t *p, int32_t n) { return check(bt_call_write(handle_, p, n)); }
    /// Wait for data. Return up to n bytes, or zero at EOF for positive n.
    int read(uint8_t *p, int32_t n) { return check(bt_call_read(handle_, p, n)); }
    /// Set a deadline relative to now for pending and future I/O. Zero clears it.
    void deadline(uint32_t ms) { check(bt_call_deadline(handle_, ms)); }
    /// Wait for audio delivery and, with LAPM, peer acknowledgment before destruction.
    void drain(uint32_t ms = 30000) { check(bt_call_drain(handle_, ms)); }
};

/// Refreshing PBX contact. Destruction unregisters it.
class Registration : public Resource {
    friend class SIP;
    Registration() = default;
public:
    /// True once the refresh loop stops.
    bool done() const { return check(bt_registration_done(handle_)) != 0; }
    /// Unregister explicitly to report terminal errors.
    void close() {
        if (handle_) check(bt_destroy(std::exchange(handle_, 0)));
    }
};

/// UDP phone. Keep it alive until all calls and registrations have closed.
class SIP : public Resource {
public:
    /// Ordered names such as "PCMA,PCMU", 0–200 ms jitter buffer and optional G.711 switching.
    struct Codecs { std::string names; uint32_t jitter_ms = 0; bool auto_g711 = false; };
    /// Bind with explicit media options. Port zero selects an available port.
    explicit SIP(Codecs codecs, const std::string& ip = "127.0.0.1", uint16_t port = 0,
                 const std::string& user = "", const std::string& password = "") {
        check(bt_phone_create_media(text(ip), port, text(user), text(password),
                                    text(codecs.names), codecs.jitter_ms, codecs.auto_g711, &handle_));
    }
    /// Offer PCMA and PCMU. Set mulaw to prefer PCMU.
    explicit SIP(const std::string& ip = "127.0.0.1", uint16_t port = 0,
                 const std::string& user = "", const std::string& password = "",
                 bool mulaw = false) {
        check(bt_phone_create(text(ip), port, text(user), text(password), mulaw, &handle_));
    }
    /// Register a SIP contact. Zero expiry requests one hour. Zero keepalive disables OPTIONS.
    Registration register_contact(const std::string& uri, uint32_t expiry_s = 0,
                                  uint32_t keepalive_s = 0, uint32_t ms = 10000) {
        Registration r;
        check(bt_register(handle_, text(uri), expiry_s, keepalive_s, ms, &r.handle_));
        return r;
    }
    /// Dial a SIP URI. The timeout covers signaling, training and link setup.
    /// Set max_rate (BT_AUTO only) and carrier_loss_ms in the final options argument.
    Call dial(const std::string& uri, bt_config_t config = bt_default_config(),
              uint32_t link = BT_LINK_OFF, uint32_t ms = 30000, bt_line_options_t options = {}) {
        Call c;
        check(bt_dial_ex(handle_, text(uri), &config, link, &options, ms, &c.handle_));
        return c;
    }
    /// Wait for one incoming call and training. The role is set automatically.
    /// Line options apply only to this call, as for dial().
    Call accept(bt_config_t config = bt_default_config(), uint32_t link = BT_LINK_OFF,
                uint32_t ms = 0, bt_line_options_t options = {}) {
        Call c;
        check(bt_accept_ex(handle_, &config, link, &options, ms, &c.handle_));
        return c;
    }
    /// Send a TIFF over G.711 and wait for confirmation. Timeout covers the whole call.
    void send_fax(const std::string& uri, const std::string& path, uint32_t timeout_ms = 900000) {
        check(bt_fax_send(handle_, uri.c_str(), path.c_str(), timeout_ms));
    }
    /// Answer one G.711 fax and create a new TIFF without overwriting.
    void receive_fax(const std::string& path, uint32_t timeout_ms = 900000) {
        check(bt_fax_receive(handle_, path.c_str(), timeout_ms));
    }
    /// Send a TIFF using a direct T.38 offer and wait for confirmation.
    void send_fax_t38(const std::string& uri, const std::string& path, uint32_t timeout_ms = 900000) {
        check(bt_fax_send_t38(handle_, uri.c_str(), path.c_str(), timeout_ms));
    }
    /// Answer one direct T.38 fax and create a new TIFF without overwriting.
    void receive_fax_t38(const std::string& path, uint32_t timeout_ms = 900000) {
        check(bt_fax_receive_t38(handle_, path.c_str(), timeout_ms));
    }
};

/// Streaming in-band tone generator and detector. Reuse across audio blocks.
class DTMF : public Resource {
public:
    /// Configure sample rate in Hz, durations in milliseconds and level in dBm0 per tone.
    explicit DTMF(uint32_t rate = 8000, uint32_t tone_ms = 100,
                  uint32_t gap_ms = 70, double level = -10) {
        check(bt_dtmf_create(rate, tone_ms, gap_ms, level, &handle_));
    }
    /// Queue ASCII keypad digits. More than 256 throws std::length_error.
    void queue(const std::string& keys) {
        if (keys.size() > 256) throw std::length_error("too many digits");
        check(bt_dtmf_queue(handle_, keys.data(), static_cast<int32_t>(keys.size())));
    }
    /// Return samples used including gaps. Zero-fill the unused suffix.
    int generate(int16_t *p, int32_t n) { return check(bt_dtmf_generate(handle_, p, n)); }
    /// Return digits copied, without a NUL. Provide capacity of at least 1 + n/160.
    int detect(const int16_t *p, int32_t n, char *digits, int32_t capacity) {
        return check(bt_dtmf_detect(handle_, p, n, digits, capacity));
    }
};
}
