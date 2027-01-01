package baudtone

import "baudtone/v42"

// State tracks the modem lifecycle from Idle to Closed.
type State uint8

const (
	Idle State = iota
	Originating
	Answering
	Handshake
	Training
	Connected
	Disconnected
	Closed
)

// EventType identifies a modem transition, measurement or receive error.
type EventType uint8

const (
	CarrierDetected EventType = iota + 1
	CarrierLost
	TrainingStarted
	TrainingCompleted
	TrainingFailed
	ConnectionEstablished
	FramingError
	ParityError
	BufferOverflow
	BreakDetected
	AnswerToneDetected
	RateNegotiated
	LinkEstablished
	LinkFailed
	StandardSelected // Value is the local data profile chosen by Auto
)

// Event records a notification at the current receive sample index.
// If the 128-event queue overflows, the oldest event is discarded.
type Event struct {
	Type        EventType
	SampleIndex uint64
	Value       float64
	Err         error
}

// Stats is a snapshot since creation or the last reset. Check Standard for
// the selected profile and TxBitRate and RxBitRate for the trained rates.
type Stats struct {
	Standard                                                      Standard // local profile; Auto until selection completes
	V8                                                            bool     // completed CM/JM/CJ exchange, not legacy fallback
	Link                                                          v42.Stats
	RxBytes, TxBytes, RxBits, TxBits                              uint64
	RxSamples, TxSamples                                          uint64
	FramingErrors, ParityErrors, Breaks, Overflows, DroppedEvents uint64
	CarrierFrequency, SignalLevelDBm0, TimingError                float64
	// Actual rates after carrier acquisition, including V.22bis fallback.
	TxBitRate, RxBitRate int
	Retrains             uint64
	// V.22bis, V.32 and V.32bis equalizer and decision-directed carrier diagnostics.
	FrequencyOffset, SNR float64
	Constellation        complex128
	Equalizer            [9]complex128
}
