package v32

import (
	"math"
	"math/cmplx"

	"baudtone/dsp"
	"baudtone/internal/burst"
)

// V.32 Figure 4. The caller sends AA, CC, then waits for R1 before
// sending R2. The answerer sends AC, CA, AC and R1, waits for R2 and
// sends R3. Each rate signal includes its preceding S, S-bar and TRN.
type stage uint8

const (
	listen stage = iota
	aa
	cc
	ac
	ca
	acAgain
	quiet
	waitR1
	sendR1
	waitR2
	sendR2
	sendR3
	sendE
	data
)

const (
	trnLength  = 1536
	turnaround = 173 // 64 symbols less 20 samples each for detector and TX filter
)

// Pump owns both directions of one call. Next and Push advance independent
// sample clocks, normally in alternating blocks of up to 20 ms.
type Pump struct {
	caller            bool
	initialRates      uint16
	peak, threshold   float64
	delay, toneLength int64
	tone, upper, ans  dsp.Correlator

	txTime, rxTime int64
	echo           dsp.Echo
	local          [1024]int16
	extended       *[4096]int16 // only for transmit leads over 128 ms
	AnswerSeen     bool
	trainingState
}

// Only this part of the pump is discarded when renegotiating the rate.
type trainingState struct {
	start, change, firstFlip    int64
	tx                          burst.Modulator
	rx                          receiver
	code                        coder
	index, extraS, width        int
	rates, selected             uint16
	stage                       stage
	finish                      bool
	upperTone                   bool
	phasors                     [80]complex128
	stable, answerRun           int
	trainFrom, trainUntil       int64
	power                       float64
	quietSamples                int
	requestSamples, poorSamples int
	lastSample                  float64
}

func New(caller bool, maxRate int, peak, threshold float64, delay, tone int64) *Pump {
	rates := uint16(rate4800)
	if maxRate == 9600 {
		rates |= rate9600 | coded
	}
	return newPump(caller, rates, peak, threshold, delay, tone)
}

func newPump(caller bool, rates uint16, peak, threshold float64, delay, tone int64) *Pump {
	p := &Pump{caller: caller, peak: peak, threshold: threshold, initialRates: rates,
		delay: delay, toneLength: tone}
	if caller {
		p.ans = dsp.NewCorrelator(8000, 2100, 80)
		p.tone = dsp.NewCorrelator(8000, 600, 40)
		p.upper = dsp.NewCorrelator(8000, 3000, 40)
	} else {
		p.tone = dsp.NewCorrelator(8000, 1800, 40)
	}
	p.startCall()
	return p
}

// NewBis advertises V.32bis and all rates up to maxRate, including
// the V.32 fallback rates supported by the local profile.
func NewBis(caller bool, maxRate int, peak, threshold float64, delay, tone int64) *Pump {
	return newPump(caller, bisRates(maxRate), peak, threshold, delay, tone)
}

func bisRates(maxRate int) uint16 {
	rates := uint16(rate4800 | bis)
	for width, bit := range rateBits {
		if width*2400 <= maxRate {
			rates |= bit
		}
	}
	return rates
}

// Reset starts a fresh call at the original rate cap, reusing the pump
// and tone detector windows. No echo or timing state crosses calls.
func (p *Pump) Reset() {
	p.txTime, p.rxTime = 0, 0
	p.echo = dsp.Echo{}
	// Push only reads samples written since txTime was reset.
	p.startCall()
}

func (p *Pump) startCall() {
	p.restart(p.initialRates)
	if !p.caller {
		p.start, p.change = p.delay, p.delay+p.toneLength
	}
}

func (p *Pump) restart(rates uint16) {
	p.AnswerSeen = false
	p.tone.Reset()
	if p.caller {
		p.upper.Reset()
		p.ans.Reset()
	}
	p.trainingState = trainingState{
		rates: rates,
		tx:    burst.NewModulator(2400, 1800, .25), rx: newReceiver(!p.caller),
	}
}

func (p *Pump) Training() bool { return p.stage >= waitR1 }
func (p *Pump) Rate() int {
	if p.stage == data && p.index >= 128 && p.rx.data >= 128+p.rx.delay() {
		return p.width * 2400
	}
	return 0
}
func (p *Pump) Power() float64 { return p.power }

// Retrain checks the last echo-cancelled sample for V.32 §5.5 AA/AC signals.
// The requester drops one rate; a responder retains its existing cap.
func (p *Pump) Retrain() bool {
	if p.selected&bis != bis || p.Rate() == 0 {
		return false
	}
	tone := p.tone.Push(p.lastSample)
	if p.caller {
		tone = max(tone, p.upper.Push(p.lastSample))
	}
	if tone > max(p.threshold, .28*p.power) {
		p.requestSamples++
	} else {
		p.requestSamples = 0
	}
	// Require sustained decision error after convergence. Let the normal
	// carrier-loss timer handle silence rather than retraining a dead line.
	limit := [...]float64{2: 5, 3: 1.6, 4: .8, 5: .4, 6: .2}
	if p.rx.data > 1200 && p.power > p.threshold && p.rx.noise > limit[p.width] {
		p.poorSamples++
	} else {
		p.poorSamples = max(0, p.poorSamples-2)
	}
	if p.requestSamples < 427 && p.poorSamples < 2400 {
		return false
	}
	width := p.width
	if p.poorSamples >= 2400 {
		width = max(2, width-1)
	}
	// A request can arrive part-way through a receive block whose entire
	// transmit block has already been rendered. Preserve the reference
	// samples and both clocks so echo cancellation stays aligned.
	p.restart(bisRates(width * 2400))
	if p.caller {
		p.begin(aa)
	} else {
		p.begin(ac)
	}
	return true
}
func (p *Pump) Diagnostics() (complex128, [9]complex128, float64, float64) {
	r := &p.rx
	if r.index == 0 {
		return 0, r.eq.Taps, 0, 0
	}
	return r.symbol, r.eq.Taps, r.frequency * 2400 / (2 * math.Pi), 10 * math.Log10(40/max(r.noise, 1e-10))
}

func (p *Pump) begin(s stage) {
	p.stage = s
	p.index = 0
	p.start = p.txTime
	p.change = 0
	p.stable = 0
}

func (p *Pump) train(s stage) {
	p.begin(s)
	p.code = newCoder(p.caller)
	// Only the first TRN in each direction has a silent far end.
	if s != sendR3 {
		p.trainFrom = p.txTime + int64(272+p.extraS+128)*10/3
		p.trainUntil = p.txTime + int64(272+p.extraS+trnLength)*10/3
	}
}

func (p *Pump) Next(get func() byte) int16 {
	x := p.transmit(get)
	if p.extended == nil && p.txTime-p.rxTime >= int64(len(p.local)) {
		p.extended = new([4096]int16)
		for i := p.rxTime; i < p.txTime; i++ {
			p.extended[i%int64(len(p.extended))] = p.local[i%int64(len(p.local))]
		}
	}
	if p.extended != nil {
		p.extended[p.txTime%int64(len(p.extended))] = x
	} else {
		p.local[p.txTime%int64(len(p.local))] = x
	}
	p.txTime++
	return x
}

func (p *Pump) transmit(get func() byte) int16 {
	if p.stage == listen {
		if p.caller || p.txTime < p.start {
			return 0
		}
		if p.txTime < p.change {
			n := p.txTime - p.start
			v := p.peak * math.Sin(2*math.Pi*2100*float64(n)/8000)
			if n/3600%2 != 0 {
				v = -v
			}
			return dsp.Clip(v)
		}
		if p.txTime < p.change+600 {
			return 0
		}
		p.begin(ac)
	}
	if p.tx.Ready() {
		if p.change != 0 && p.txTime >= p.change && p.index%2 == 0 {
			switch p.stage {
			case aa:
				p.begin(cc)
			case ac:
				p.begin(ca)
			case ca:
				p.begin(acAgain)
			case quiet:
				p.train(sendR1)
			}
		}
		p.tx.Symbol(p.nextSymbol(get))
		p.index++
	}
	return p.tx.Next(p.peak / math.Sqrt(40))
}

func (p *Pump) nextSymbol(get func() byte) complex128 {
	i := p.index
	switch p.stage {
	case aa:
		return phases[0]
	case cc:
		return phases[2]
	case ac, acAgain:
		return phases[2*(i&1)]
	case ca:
		return phases[2*(1-(i&1))]
	case sendR1, sendR2, sendR3:
		i -= p.extraS
		switch {
		case i < 256:
			return phases[i&1]
		case i < 272:
			return phases[2+(i&1)]
		case i < 272+trnLength:
			return p.code.training(i - 272)
		}
		if !p.finish || i%8 != 0 {
			w := p.rates
			if p.stage == sendR3 {
				w = p.selected
			}
			return p.code.encode(int(rateSync|w)>>(2*(i%8)), 2)
		}
		p.begin(sendE)
		fallthrough
	case sendE:
		if p.index < 8 {
			return p.code.encode(int(rateSync|p.selected|end)>>(2*p.index), 2)
		}
		p.code.trellis = burst.Trellis{Diff: gray[p.code.phase]}
		p.begin(data)
		fallthrough
	case data:
		q := 0
		for k := range p.width {
			b := byte(1)
			if p.Rate() != 0 {
				b = get()
			}
			q |= int(b) << k
		}
		return p.code.encode(q, p.width)
	}
	return 0
}

func (p *Pump) Push(x int16, put func(byte)) {
	n := p.rxTime
	p.rxTime++
	var local int16
	if n < p.txTime {
		if p.extended == nil {
			local = p.local[n%int64(len(p.local))]
		} else if p.txTime-n <= int64(len(p.extended)) {
			local = p.extended[n%int64(len(p.extended))]
		}
	}
	x = p.echo.Cancel(local, x, n >= p.trainFrom && n < p.trainUntil)
	y := float64(x)
	p.lastSample = y
	p.power += .025 * (y*y - p.power)
	if p.stage < waitR1 {
		p.startup(y)
		return
	}
	if p.stage == sendR1 {
		// S alternates A and B, so half its power is at 1800 Hz.
		energy := p.tone.Push(y)
		if p.index >= 272+trnLength && energy > max(p.threshold, .25*p.power) {
			p.stable++
			if p.stable >= 80 {
				p.begin(waitR2)
			}
		} else {
			p.stable = 0
		}
		return
	}
	// The second answerer training sequence cannot start until R2.
	if p.stage == sendR2 && p.index < 272+p.extraS+trnLength {
		return
	}
	// Suppress decisions from silence during the carrier-loss hangover,
	// allowing the matched filter, equalizer and traceback to drain.
	if y*y < p.threshold/4 {
		p.quietSamples++
	} else {
		p.quietSamples = 0
	}
	if p.Rate() == 0 || p.quietSamples >= 25+p.rx.delay()*10/3 {
		put = nil
	}
	if w := p.rx.push(x, put); w != 0 {
		p.rateWord(w)
	}
}

func (p *Pump) startup(x float64) {
	energy := p.tone.Push(x)
	a := p.tone.Phasor()
	if p.caller {
		// Track the stronger of the two AC sidebands until the first
		// reversal, then stay on the same sideband for the second.
		upper := p.upper.Push(x)
		if p.firstFlip == 0 && p.stable < 40 {
			p.upperTone = upper > energy
		}
		if p.upperTone {
			energy, a = upper, p.upper.Phasor()
		}
	}
	idx := p.rxTime % int64(len(p.phasors))
	prev := p.phasors[idx]
	p.phasors[idx] = 0
	if p.stable >= 40 {
		p.phasors[idx] = a
	}
	if energy > max(p.threshold, .22*p.power) {
		p.stable++
	} else {
		p.stable = 0
	}
	flip := real(a*cmplx.Conj(prev)) < 0 && burst.Power(prev) > 2*p.threshold
	switch p.stage {
	case listen:
		if !p.caller {
			return
		}
		if p.ans.Push(x) > max(p.threshold, .55*p.power) {
			p.answerRun++
			if p.answerRun >= 800 {
				p.AnswerSeen = true
			}
		}
		if p.answerRun >= 8000 || p.stable >= 80 {
			p.begin(aa)
		}
	case ac:
		if p.index >= 128 && p.stable >= 214 && p.change == 0 {
			p.change = p.txTime
		}
	case aa, ca:
		if p.change == 0 && p.rxTime-p.start >= 100 && flip {
			p.firstFlip = p.rxTime
			p.change = p.rxTime + turnaround
		}
	case cc:
		if p.rxTime-p.firstFlip > 180 && flip {
			p.extraS = int((p.rxTime-p.firstFlip)*3/10) &^ 1
			p.begin(waitR1)
		}
	case acAgain:
		if energy < max(p.threshold, .1*p.power) {
			p.begin(quiet)
			p.change = p.txTime + 53 // 16 silent symbols before S
		}
	}
}

func (p *Pump) rateWord(w uint16) {
	if w&end == end {
		if (p.stage == sendR3 || p.finish) && w&^(rateSync|end|reserved) == p.selected {
			p.rx.startData(p.width)
			p.finish = true
		}
		return
	}
	if p.stage != waitR1 && p.stage != waitR2 && p.stage != sendR2 {
		return
	}
	// The caller limits its R2 offer, the answerer chooses in R3.
	// Once R3 arrives the caller must honour the answerer's selection.
	local := p.rates
	if p.stage != sendR2 && local&w&bis == bis {
		local = p.rx.limitRates(local)
	}
	common, selected, width := negotiate(local, w)
	if width == 0 {
		return
	}
	p.selected, p.width = selected, width
	switch p.stage {
	case waitR1:
		p.rates = common
		p.rx = newReceiver(false)
		p.train(sendR2)
	case waitR2:
		p.train(sendR3)
	case sendR2:
		p.finish = true
	}
}
