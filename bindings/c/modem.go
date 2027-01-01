//go:build cgo

package main

/*
#define BT_IMPLEMENTATION
#include "baudtone.h"
*/
import "C"

import (
	"time"
	"unsafe"

	bt "baudtone"
	"baudtone/serial"
)

//export bt_default_config
func bt_default_config() C.bt_config_t {
	return C.bt_config_t{abi: C.BT_ABI_VERSION, standard: C.BT_V21, sample_rate: 8000, data_bits: 8, stop_bits: 1, tx_level_dbm0: -14, threshold_dbm0: -42, lead_ms: 100}
}

func ms(x C.uint32_t) time.Duration { return time.Duration(x) * time.Millisecond }

func config(c *C.bt_config_t) (bt.Config, error) {
	if c == nil || c.abi != C.BT_ABI_VERSION || c.standard > 255 || c.role > 1 || c.parity > 2 || c.data_bits > 8 || c.stop_bits > 2 ||
		c.reverse_channels > 1 || c.raw_bits > 1 || c.wait_carrier > 1 || c.immediate > 1 {
		return bt.Config{}, bt.ErrConfig
	}
	return bt.Config{Standard: bt.Standard(c.standard), Role: bt.Role(c.role), SampleRate: int(c.sample_rate),
		Serial:   serial.Config{DataBits: int(c.data_bits), Parity: serial.Parity(c.parity), StopBits: int(c.stop_bits)},
		Training: bt.TrainingConfig{WaitCarrier: c.wait_carrier != 0, Immediate: c.immediate != 0, Lead: ms(c.lead_ms), Timeout: ms(c.timeout_ms), AnswerDelay: ms(c.delay_ms), AnswerTone: ms(c.answer_tone_ms)},
		Carrier:  bt.CarrierConfig{ThresholdDBm0: float64(c.threshold_dbm0)}, TxLevelDBm0: float64(c.tx_level_dbm0),
		RawBits: c.raw_bits != 0, ReverseChannels: c.reverse_channels != 0}, nil
}

//export bt_create
func bt_create(c *C.bt_config_t, out *C.bt_handle_t) C.int32_t {
	return bt_create_ex(c, 0, nil, out)
}

//export bt_create_link
func bt_create_link(c *C.bt_config_t, link C.uint32_t, out *C.bt_handle_t) C.int32_t {
	return bt_create_ex(c, link, nil, out)
}

//export bt_create_ex
func bt_create_ex(c *C.bt_config_t, link C.uint32_t, options *C.bt_line_options_t, out *C.bt_handle_t) C.int32_t {
	return create(c, out, false, link, options)
}

//export bt_create_simplex
func bt_create_simplex(c *C.bt_config_t, out *C.bt_handle_t) C.int32_t {
	return bt_create_simplex_ex(c, nil, out)
}

//export bt_create_simplex_ex
func bt_create_simplex_ex(c *C.bt_config_t, options *C.bt_line_options_t, out *C.bt_handle_t) C.int32_t {
	return create(c, out, true, 0, options)
}

func lineConfig(c *C.bt_config_t, link C.uint32_t, options *C.bt_line_options_t) (bt.Config, error) {
	cfg, err := config(c)
	cfg.Training.AutoRetrain = link&C.BT_AUTO_RETRAIN != 0
	link &^= C.BT_AUTO_RETRAIN
	if err != nil || link > C.BT_V42BIS {
		return bt.Config{}, bt.ErrConfig
	}
	cfg.Link = bt.LinkMode(link)
	if options != nil {
		cfg.Carrier.Loss = ms(options.carrier_loss_ms)
		if options.max_rate != 0 {
			if err := cfg.SetMaxRate(int(options.max_rate)); err != nil {
				return bt.Config{}, err
			}
		}
	}
	return cfg, nil
}

func create(c *C.bt_config_t, out *C.bt_handle_t, simplex bool, link C.uint32_t, options *C.bt_line_options_t) C.int32_t {
	cfg, err := lineConfig(c, link, options)
	if out == nil || err != nil {
		return C.BT_INVALID
	}
	if simplex {
		cfg.Training.BypassHandshake = true
		cfg.Training.WaitCarrier = false
	}
	m, err := bt.New(cfg)
	if err != nil {
		return status(err)
	}
	*out = store(m)
	return 0
}

//export bt_reset
func bt_reset(h C.bt_handle_t) C.int32_t {
	m := lookup(h)
	if m == nil {
		return C.BT_BAD_HANDLE
	}
	return status(m.Reset())
}

//export bt_start
func bt_start(h C.bt_handle_t) C.int32_t {
	m := lookup(h)
	if m == nil {
		return C.BT_BAD_HANDLE
	}
	return status(m.Start())
}

//export bt_hangup
func bt_hangup(h C.bt_handle_t) C.int32_t {
	m := lookup(h)
	if m == nil {
		return C.BT_BAD_HANDLE
	}
	return status(m.Hangup())
}

//export bt_state
func bt_state(h C.bt_handle_t) C.int32_t {
	m := lookup(h)
	if m == nil {
		return C.BT_BAD_HANDLE
	}
	return C.int32_t(m.State())
}

//export bt_carrier
func bt_carrier(h C.bt_handle_t) C.int32_t {
	m := lookup(h)
	if m == nil {
		return C.BT_BAD_HANDLE
	}
	if m.Carrier() {
		return 1
	}
	return 0
}

type statistics interface{ Stats() bt.Stats }

//export bt_retrains
func bt_retrains(h C.bt_handle_t, out *C.uint64_t) C.int32_t {
	m := get[statistics](h)
	if m == nil {
		return C.BT_BAD_HANDLE
	}
	if out == nil {
		return C.BT_INVALID
	}
	*out = C.uint64_t(m.Stats().Retrains)
	return C.BT_OK
}

//export bt_link_stats
func bt_link_stats(h C.bt_handle_t, out *C.bt_link_stats_t) C.int32_t {
	m := get[statistics](h)
	if m == nil {
		return C.BT_BAD_HANDLE
	}
	if out == nil {
		return C.BT_INVALID
	}
	s := m.Stats().Link
	*out = C.bt_link_stats_t{
		tx_frames: C.uint64_t(s.TxFrames), rx_frames: C.uint64_t(s.RxFrames),
		bad_frames: C.uint64_t(s.BadFrames), retransmissions: C.uint64_t(s.Retransmissions),
		tx_octets: C.uint64_t(s.TxOctets), rx_octets: C.uint64_t(s.RxOctets),
	}
	if s.TxCompression {
		out.tx_compression = 1
	}
	if s.RxCompression {
		out.rx_compression = 1
	}
	return 0
}

//export bt_tx_bit_rate
func bt_tx_bit_rate(h C.bt_handle_t) C.int32_t {
	m := get[statistics](h)
	if m == nil {
		return C.BT_BAD_HANDLE
	}
	return C.int32_t(m.Stats().TxBitRate)
}

//export bt_rx_bit_rate
func bt_rx_bit_rate(h C.bt_handle_t) C.int32_t {
	m := get[statistics](h)
	if m == nil {
		return C.BT_BAD_HANDLE
	}
	return C.int32_t(m.Stats().RxBitRate)
}

//export bt_receive
func bt_receive(h C.bt_handle_t, p *C.int16_t, n C.int32_t) C.int32_t {
	m := lookup(h)
	if m == nil {
		return C.BT_BAD_HANDLE
	}
	if n < 0 || (n > 0 && p == nil) {
		return C.BT_INVALID
	}
	return status(m.Receive(unsafe.Slice((*int16)(unsafe.Pointer(p)), n)))
}

//export bt_transmit
func bt_transmit(h C.bt_handle_t, p *C.int16_t, n C.int32_t) C.int32_t {
	m := lookup(h)
	if m == nil {
		return C.BT_BAD_HANDLE
	}
	if n < 0 || (n > 0 && p == nil) {
		return C.BT_INVALID
	}
	return status(m.Transmit(unsafe.Slice((*int16)(unsafe.Pointer(p)), n)))
}

func transfer(h C.bt_handle_t, p *C.uint8_t, n C.int32_t, fn func(bt.Modem, []byte) (int, error)) C.int32_t {
	m := lookup(h)
	if m == nil {
		return C.BT_BAD_HANDLE
	}
	if n < 0 || (n > 0 && p == nil) {
		return C.BT_INVALID
	}
	size, err := fn(m, unsafe.Slice((*byte)(unsafe.Pointer(p)), n))
	if size != 0 {
		return C.int32_t(size)
	}
	return status(err)
}

//export bt_write
func bt_write(h C.bt_handle_t, p *C.uint8_t, n C.int32_t) C.int32_t {
	return transfer(h, p, n, bt.Modem.Write)
}

//export bt_read
func bt_read(h C.bt_handle_t, p *C.uint8_t, n C.int32_t) C.int32_t {
	return transfer(h, p, n, bt.Modem.ReadAvailable)
}

//export bt_write_bits
func bt_write_bits(h C.bt_handle_t, p *C.uint8_t, n C.int32_t) C.int32_t {
	return transfer(h, p, n, bt.Modem.WriteBits)
}

//export bt_read_bits
func bt_read_bits(h C.bt_handle_t, p *C.uint8_t, n C.int32_t) C.int32_t {
	return transfer(h, p, n, bt.Modem.ReadBits)
}

//export bt_send_break
func bt_send_break(h C.bt_handle_t, d C.uint32_t) C.int32_t {
	m := lookup(h)
	if m == nil {
		return C.BT_BAD_HANDLE
	}
	return status(m.SendBreak(ms(d)))
}

//export bt_stats
func bt_stats(h C.bt_handle_t, out *C.bt_stats_t) C.int32_t {
	m := lookup(h)
	if m == nil {
		return C.BT_BAD_HANDLE
	}
	if out == nil {
		return C.BT_INVALID
	}
	s := m.Stats()
	*out = C.bt_stats_t{rx_bytes: C.uint64_t(s.RxBytes), tx_bytes: C.uint64_t(s.TxBytes), rx_bits: C.uint64_t(s.RxBits), tx_bits: C.uint64_t(s.TxBits),
		rx_samples: C.uint64_t(s.RxSamples), tx_samples: C.uint64_t(s.TxSamples), framing_errors: C.uint64_t(s.FramingErrors), parity_errors: C.uint64_t(s.ParityErrors),
		breaks: C.uint64_t(s.Breaks), overflows: C.uint64_t(s.Overflows), dropped_events: C.uint64_t(s.DroppedEvents),
		carrier_frequency: C.double(s.CarrierFrequency), signal_level_dbm0: C.double(s.SignalLevelDBm0), timing_error: C.double(s.TimingError)}
	return 0
}

//export bt_next_event
func bt_next_event(h C.bt_handle_t, out *C.bt_event_t) C.int32_t {
	m := lookup(h)
	if m == nil {
		return C.BT_BAD_HANDLE
	}
	if out == nil {
		return C.BT_INVALID
	}
	var e [1]bt.Event
	if m.ReadEvents(e[:]) == 0 {
		return 0
	}
	*out = C.bt_event_t{sample_index: C.uint64_t(e[0].SampleIndex), value: C.double(e[0].Value), _type: C.int32_t(e[0].Type), error: status(e[0].Err)}
	return 1
}
