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
	caller                                   bool
	peak, threshold                          float64
	txTime, rxTime, start, change, firstFlip int64
	stage                                    stage
	tx                                       burst.Modulator
	rx                                       receiver
	code                                     coder
	index, extraS, width                     int
	rates, selected                          uint16
	finish                                   bool
	tone, upper, ans                         dsp.Correlator
	phasors                                  [80]complex128
	stable, answerRun                        int
	echo                                     dsp.Echo
	local                                    [4096]int16
	trainFrom, trainUntil                    int64
	power                                    float64
	quietSamples                             int
	upperTone                                bool
	AnswerSeen                               bool
}

func New(caller bool, maxRate int, peak, threshold float64, delay, tone int64) *Pump {
	p := &Pump{caller: caller, peak: peak, threshold: threshold,
		tx: burst.NewModulator(2400, 1800, .25), rx: newReceiver(!caller),
		rates: rate4800, ans: dsp.NewCorrelator(8000, 2100, 80)}
	if maxRate == 9600 {
		p.rates |= rate9600 | coded
	}
	if caller {
		p.tone = dsp.NewCorrelator(8000, 600, 40)
		p.upper = dsp.NewCorrelator(8000, 3000, 40)
	} else {
		p.tone = dsp.NewCorrelator(8000, 1800, 40)
		p.start = delay
		p.change = delay + tone
	}
	return p
}

// NewBis advertises V.32bis and all rates up to maxRate, including
// the V.32 fallback rates supported by the local profile.
func NewBis(caller bool, maxRate int, peak, threshold float64, delay, tone int64) *Pump {
	p := New(caller, 4800, peak, threshold, delay, tone)
	p.rates |= bis
	for width, bit := range rateBits {
		if width*2400 <= maxRate {
			p.rates |= bit
		}
	}
	return p
}

func (p *Pump) Training() bool { return p.stage >= waitR1 }
func (p *Pump) Rate() int {
	if p.stage == data && p.index >= 128 && p.rx.data >= 128+p.rx.delay() {
		return p.width * 2400
	}
	return 0
}
func (p *Pump) Power() float64 { return p.power }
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
	p.local[p.txTime%int64(len(p.local))] = x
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
	if n < p.txTime && p.txTime-n <= int64(len(p.local)) {
		local = p.local[n%int64(len(p.local))]
	}
	x = p.echo.Cancel(local, x, n >= p.trainFrom && n < p.trainUntil)
	y := float64(x)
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
