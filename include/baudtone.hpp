#pragma once
#include "baudtone.h"
#include <stdexcept>
#include <string>
#include <utility>

namespace baudtone {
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
    bt_handle_t native_handle() const noexcept { return handle_; }
};

class Line : public Resource {
public:
    uint64_t retrains() const {
        uint64_t count;
        check(bt_retrains(handle_, &count));
        return count;
    }
    int tx_bit_rate() const { return check(bt_tx_bit_rate(handle_)); }
    int rx_bit_rate() const { return check(bt_rx_bit_rate(handle_)); }
    bt_link_stats_t link_stats() const {
        bt_link_stats_t stats{};
        check(bt_link_stats(handle_, &stats));
        return stats;
    }
};

class Modem : public Line {
public:
    explicit Modem(bt_config_t config = bt_default_config(), bool simplex = false,
                   uint32_t link = BT_LINK_OFF) {
        if (simplex && link) throw std::invalid_argument("LAPM needs full duplex");
        check(simplex ? bt_create_simplex(&config, &handle_) :
                        bt_create_link(&config, link, &handle_));
    }
    void receive(const int16_t *p, int32_t n) { check(bt_receive(handle_, p, n)); }
    void transmit(int16_t *p, int32_t n) { check(bt_transmit(handle_, p, n)); }
    int write(const uint8_t *p, int32_t n) { return check(bt_write(handle_, p, n)); }
    int read(uint8_t *p, int32_t n) { return check(bt_read(handle_, p, n)); }
    bool carrier() const { return check(bt_carrier(handle_)) != 0; }
    void reset() { check(bt_reset(handle_)); }
};

class Call : public Line {
    friend class SIP;
    Call() = default;
public:
    std::string audio_codec() const {
        char name[16];
        check(bt_call_codec(handle_, name, sizeof name));
        return name;
    }
    bt_rtp_stats_t rtp_stats() const {
        bt_rtp_stats_t stats{};
        check(bt_call_rtp_stats(handle_, &stats));
        return stats;
    }
    void renegotiate(const std::string& name, uint32_t ms = 5000) {
        check(bt_call_renegotiate(handle_, text(name), ms));
    }
    int write(const uint8_t *p, int32_t n) { return check(bt_call_write(handle_, p, n)); }
    int read(uint8_t *p, int32_t n) { return check(bt_call_read(handle_, p, n)); }
    void deadline(uint32_t ms) { check(bt_call_deadline(handle_, ms)); }
    void drain(uint32_t ms = 30000) { check(bt_call_drain(handle_, ms)); }
};

class Registration : public Resource {
    friend class SIP;
    Registration() = default;
public:
    bool done() const { return check(bt_registration_done(handle_)) != 0; }
    void close() {
        if (handle_) check(bt_destroy(std::exchange(handle_, 0)));
    }
};

class SIP : public Resource {
public:
    struct Codecs { std::string names; uint32_t jitter_ms = 0; bool auto_g711 = false; };
    explicit SIP(Codecs codecs, const std::string& ip = "127.0.0.1", uint16_t port = 0,
                 const std::string& user = "", const std::string& password = "") {
        check(bt_phone_create_media(text(ip), port, text(user), text(password),
                                    text(codecs.names), codecs.jitter_ms, codecs.auto_g711, &handle_));
    }
    explicit SIP(const std::string& ip = "127.0.0.1", uint16_t port = 0,
                 const std::string& user = "", const std::string& password = "",
                 bool mulaw = false) {
        check(bt_phone_create(text(ip), port, text(user), text(password), mulaw, &handle_));
    }
    Registration register_contact(const std::string& uri, uint32_t expiry_s = 0,
                                  uint32_t keepalive_s = 0, uint32_t ms = 10000) {
        Registration r;
        check(bt_register(handle_, text(uri), expiry_s, keepalive_s, ms, &r.handle_));
        return r;
    }
    Call dial(const std::string& uri, bt_config_t config = bt_default_config(),
              uint32_t link = BT_LINK_OFF, uint32_t ms = 30000) {
        Call c;
        check(bt_dial_link(handle_, text(uri), &config, link, ms, &c.handle_));
        return c;
    }
    Call accept(bt_config_t config = bt_default_config(), uint32_t link = BT_LINK_OFF, uint32_t ms = 0) {
        Call c;
        check(bt_accept_link(handle_, &config, link, ms, &c.handle_));
        return c;
    }
    void send_fax(const std::string& uri, const std::string& path, uint32_t timeout_ms = 900000) {
        check(bt_fax_send(handle_, uri.c_str(), path.c_str(), timeout_ms));
    }
    void receive_fax(const std::string& path, uint32_t timeout_ms = 900000) {
        check(bt_fax_receive(handle_, path.c_str(), timeout_ms));
    }
    void send_fax_t38(const std::string& uri, const std::string& path, uint32_t timeout_ms = 900000) {
        check(bt_fax_send_t38(handle_, uri.c_str(), path.c_str(), timeout_ms));
    }
    void receive_fax_t38(const std::string& path, uint32_t timeout_ms = 900000) {
        check(bt_fax_receive_t38(handle_, path.c_str(), timeout_ms));
    }
};

class DTMF : public Resource {
public:
    explicit DTMF(uint32_t rate = 8000, uint32_t tone_ms = 100,
                  uint32_t gap_ms = 70, double level = -10) {
        check(bt_dtmf_create(rate, tone_ms, gap_ms, level, &handle_));
    }
    void queue(const std::string& keys) {
        if (keys.size() > 256) throw std::length_error("too many digits");
        check(bt_dtmf_queue(handle_, keys.data(), static_cast<int32_t>(keys.size())));
    }
    int generate(int16_t *p, int32_t n) { return check(bt_dtmf_generate(handle_, p, n)); }
    int detect(const int16_t *p, int32_t n, char *digits, int32_t capacity) {
        return check(bt_dtmf_detect(handle_, p, n, digits, capacity));
    }
};
}
