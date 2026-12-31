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

class Modem : public Resource {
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
    int tx_bit_rate() const { return check(bt_tx_bit_rate(handle_)); }
    int rx_bit_rate() const { return check(bt_rx_bit_rate(handle_)); }
    bt_link_stats_t link_stats() const {
        bt_link_stats_t stats{};
        check(bt_link_stats(handle_, &stats));
        return stats;
    }
    void reset() { check(bt_reset(handle_)); }
};

class SIP : public Resource {
public:
    struct Codecs { std::string names; };
    explicit SIP(Codecs codecs, const std::string& ip = "127.0.0.1", uint16_t port = 0,
                 const std::string& user = "", const std::string& password = "") {
        if (codecs.names.find('\0') != std::string::npos) throw std::invalid_argument("invalid codec list");
        check(bt_phone_create_codecs(ip.c_str(), port, user.c_str(), password.c_str(),
                                     codecs.names.c_str(), &handle_));
    }
    explicit SIP(const std::string& ip = "127.0.0.1", uint16_t port = 0,
                 const std::string& user = "", const std::string& password = "",
                 bool mulaw = false) {
        check(bt_phone_create(ip.c_str(), port, user.c_str(), password.c_str(), mulaw, &handle_));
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
