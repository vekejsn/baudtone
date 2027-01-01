package baudtone

import "baudtone/v42"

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
)

type Event struct {
	Type        EventType
	SampleIndex uint64
	Value       float64
	Err         error
}

type Stats struct {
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
