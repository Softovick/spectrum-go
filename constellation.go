package main

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

const (
	constellationMaxSyms         = 16384
	constellationRrcAlpha        = 0.35
	constellationRrcSpan         = 8
	constellationRrcRes          = 256
	constellationTrackWidth      = 3
	constellationCWThreshold     = 0.25
	constellationQualityFloor    = 0.5
	constellationMismatchMargin  = 0.70
	constellationMismatchEqual   = 1.02
	constellationMismatchInvalid = 1.10
	constellationMaxSnrDB        = 99.0
)

var (
	constellationModeList = []string{"bpsk", "qpsk", "8psk", "16apsk", "32apsk", "cw"}
	codeRateList          = []string{"", "1/4", "1/3", "2/5", "1/2", "3/5", "2/3", "3/4", "4/5", "5/6", "8/9", "9/10"}
	rrcLUT                []float64
)

type Constellation struct {
	Points       []complex128 // normalized RMS radius 1
	Modulation   string
	Order        int     // 1=CW, 2=BPSK, 4=QPSK, 8=8PSK, 16=16APSK, 32=32APSK
	Hint         string  // suggested alternative modulation when selected mode fits poorly
	Quality      float64 // 0..1, 1 is best
	Evm          float64
	SnrDB        float64
	RelErr       float64
	Counts       []int
	SymbolRateHz float64
	OffsetHz     float64
	Sps          float64
	Symbols      int
	Direct       bool
	ModMode      string
	RateAuto     bool
}

func normalizeModMode(s string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "bpsk", "2psk":
		return "bpsk", nil
	case "qpsk", "4psk":
		return "qpsk", nil
	case "8psk":
		return "8psk", nil
	case "16apsk":
		return "16apsk", nil
	case "32apsk":
		return "32apsk", nil
	case "cw":
		return "cw", nil
	default:
		return "", fmt.Errorf("unknown modulation %q (use bpsk, qpsk, 8psk, 16apsk, 32apsk or cw)", s)
	}
}

func parseModcod(s string) (string, string, error) {
	s = strings.TrimSpace(s)
	if s == "" || strings.EqualFold(s, "auto") {
		return "", "", nil
	}
	idx := strings.IndexAny(s, "- ")
	if idx < 0 {
		return "", "", fmt.Errorf("invalid modcod %q (use MOD-RATE, e.g. qpsk-1/4)", s)
	}
	mod, err := normalizeModMode(s[:idx])
	if err != nil {
		return "", "", fmt.Errorf("invalid modcod %q (use MOD-RATE, e.g. qpsk-1/4)", s)
	}
	rate := strings.TrimSpace(s[idx+1:])
	if rate == "" || strings.ContainsAny(rate, " \t") {
		return "", "", fmt.Errorf("invalid modcod code rate in %q", s)
	}
	return mod, rate, nil
}

func modOrder(mode string) int {
	switch mode {
	case "cw":
		return 1
	case "bpsk":
		return 2
	case "qpsk":
		return 4
	case "8psk":
		return 8
	case "16apsk":
		return 16
	case "32apsk":
		return 32
	default:
		return 0
	}
}

func modulationName(order int) string {
	switch order {
	case 1:
		return "CW"
	case 2:
		return "BPSK"
	case 4:
		return "QPSK"
	case 8:
		return "8PSK"
	case 16:
		return "16APSK"
	case 32:
		return "32APSK"
	default:
		return "?"
	}
}

func initRRC() {
	if len(rrcLUT) > 0 {
		return
	}
	n := constellationRrcSpan*constellationRrcRes + 1
	rrcLUT = make([]float64, n)
	for i := range n {
		rrcLUT[i] = rrcRaw(float64(i)/constellationRrcRes, constellationRrcAlpha)
	}
}

func rrcRaw(t, alpha float64) float64 {
	if t < 0 {
		t = -t
	}
	if t < 1e-9 {
		return 1 - alpha + 4*alpha/math.Pi
	}
	a := 1.0 / (4 * alpha)
	if math.Abs(t-a) < 1e-9 {
		return alpha / math.Sqrt2 * ((1+2/math.Pi)*math.Sin(math.Pi/(4*alpha)) + (1-2/math.Pi)*math.Cos(math.Pi/(4*alpha)))
	}
	return (math.Sin(math.Pi*t*(1-alpha)) + 4*alpha*t*math.Cos(math.Pi*t*(1+alpha))) /
		(math.Pi * t * (1 - math.Pow(4*alpha*t, 2)))
}

func rrcLookup(t float64) float64 {
	t = math.Abs(t)
	if t >= constellationRrcSpan {
		return 0
	}
	pos := t * constellationRrcRes
	i := int(pos)
	f := pos - float64(i)
	if i+1 >= len(rrcLUT) {
		return rrcLUT[len(rrcLUT)-1]
	}
	return rrcLUT[i]*(1-f) + rrcLUT[i+1]*f
}

func decodeComplex(raw []byte, format SampleFormat) []complex128 {
	var n int
	if format == SampleCS8 {
		n = len(raw) / 2
	} else {
		n = len(raw) / 4
	}
	x := make([]complex128, n)
	if n == 0 {
		return x
	}
	if format == SampleCS8 {
		for i := range n {
			re := float64(int8(raw[i*2])) * 16
			im := float64(int8(raw[i*2+1])) * 16
			x[i] = complex(re, im)
		}
	} else {
		for i := range n {
			off := i * 4
			re := float64(int16(uint16(raw[off]) | uint16(raw[off+1])<<8))
			im := float64(int16(uint16(raw[off+2]) | uint16(raw[off+3])<<8))
			x[i] = complex(re, im)
		}
	}
	return x
}

func removeMean(x []complex128) {
	if len(x) == 0 {
		return
	}
	var sr, si float64
	for _, v := range x {
		sr += real(v)
		si += imag(v)
	}
	mr, mi := sr/float64(len(x)), si/float64(len(x))
	for i, v := range x {
		x[i] = complex(real(v)-mr, imag(v)-mi)
	}
}

func estimateSymbolRate(x []complex128, fs float64) (float64, bool) {
	if len(x) < 4096 {
		return 0, false
	}
	nfft := 1
	for nfft <= len(x) && nfft < 131072 {
		nfft <<= 1
	}
	if nfft > len(x) {
		nfft >>= 1
	}
	if nfft < 4096 {
		return 0, false
	}
	meanP := 0.0
	for _, v := range x[:nfft] {
		meanP += real(v)*real(v) + imag(v)*imag(v)
	}
	meanP /= float64(nfft)
	re := make([]float64, nfft)
	im := make([]float64, nfft)
	for i := range nfft {
		v := x[i]
		p := real(v)*real(v) + imag(v)*imag(v) - meanP
		w := 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(nfft-1))
		re[i] = p * w
	}
	NewFFTPlan(nfft).FFT(re, im)
	half := nfft / 2
	lo := nfft / 2048
	if lo < 2 {
		lo = 2
	}
	if lo >= half-2 {
		return 0, false
	}
	power := make([]float64, half)
	peakBin := lo
	peakVal := -1.0
	for b := lo; b < half; b++ {
		v := re[b]*re[b] + im[b]*im[b]
		power[b] = v
		if v > peakVal {
			peakVal = v
			peakBin = b
		}
	}
	if peakBin <= lo || peakBin >= half-1 {
		return 0, false
	}
	values := append([]float64(nil), power[lo:half]...)
	med := median(values)
	if med <= 0 || peakVal < 20*med {
		return 0, false
	}
	y0, y1, y2 := power[peakBin-1], power[peakBin], power[peakBin+1]
	den := y0 - 2*y1 + y2
	delta := 0.0
	if den != 0 {
		delta = 0.5 * (y0 - y2) / den
	}
	if delta < -0.5 || delta > 0.5 {
		delta = 0
	}
	df := fs / float64(nfft)
	rs := (float64(peakBin) + delta) * df
	if rs <= fs/2048 || rs >= 0.49*fs {
		return 0, false
	}
	return rs, true
}

func estimateTimingOffset(x []complex128, fs, rs float64) float64 {
	if len(x) < 4096 || fs <= 0 || rs <= 0 {
		return 0
	}
	nfft := 1
	for nfft <= len(x) && nfft < 131072 {
		nfft <<= 1
	}
	if nfft > len(x) {
		nfft >>= 1
	}
	if nfft < 4096 {
		return 0
	}
	seg := x[:nfft]
	meanP := 0.0
	for _, v := range seg {
		meanP += real(v)*real(v) + imag(v)*imag(v)
	}
	meanP /= float64(nfft)
	nc := float64(nfft-1) / 2
	var sr, si float64
	step := 2 * math.Pi * rs / fs
	for n, v := range seg {
		p := real(v)*real(v) + imag(v)*imag(v) - meanP
		w := 0.5 - 0.5*math.Cos(2*math.Pi*float64(n)/float64(nfft-1))
		ang := step * (float64(n) - nc)
		coeff := p * w
		sr += coeff * math.Cos(ang)
		si -= coeff * math.Sin(ang)
	}
	sps := fs / rs
	tau := nc - math.Atan2(si, sr)/(2*math.Pi)*sps
	tau = math.Mod(tau, sps)
	if tau < 0 {
		tau += sps
	}
	return tau
}

// matchedFilterSymbols samples the RRC matched filter directly at symbol centers
// offset by tau samples modulo the symbol period.
func matchedFilterSymbols(x []complex128, sps, tau float64, maxSyms int) []complex128 {
	if sps <= 0 || len(x) == 0 {
		return nil
	}
	span := float64(constellationRrcSpan)
	tau = math.Mod(tau, sps)
	if tau < 0 {
		tau += sps
	}
	tbase := tau + span*sps
	avail := int(math.Floor((float64(len(x)-1)-span*sps-tbase)/sps)) + 1
	if avail < 16 {
		return nil
	}
	kgen := avail
	if kgen > maxSyms {
		kgen = maxSyms
	}
	out := make([]complex128, kgen)
	invSps := 1.0 / sps
	for k := range kgen {
		t := tbase + float64(k)*sps
		n0 := int(math.Ceil(t - span*sps))
		if n0 < 0 {
			n0 = 0
		}
		n1 := int(math.Floor(t + span*sps))
		if n1 >= len(x) {
			n1 = len(x) - 1
		}
		var sum complex128
		for n := n0; n <= n1; n++ {
			w := rrcLookup(math.Abs(t-float64(n))*invSps) * invSps
			sum += x[n] * complex(w, 0)
		}
		out[k] = sum
	}
	return out
}

func nextPow2(n int) int {
	p := 1
	for p < n {
		p <<= 1
	}
	return p
}

func cpowInt(z complex128, m int) complex128 {
	r := z
	for i := 1; i < m; i++ {
		r *= z
	}
	return r
}

type carrierResult struct {
	Points    []complex128
	Evm       float64
	RelErr    float64
	Counts    []int
	OffsetHz  float64
	Order     int
	Valid     bool
	Used      int
	RingSepOK bool
}

func toneFrequency(y []complex128, M int) (float64, float64) {
	K := len(y)
	if K < 16 {
		return 0, 0
	}
	z := make([]complex128, K)
	for i, v := range y {
		a := math.Hypot(real(v), imag(v))
		if a < 1e-30 {
			a = 1e-30
		}
		z[i] = cpowInt(v/complex(a, 0), M)
	}
	nfft := nextPow2(2 * K)
	re := make([]float64, nfft)
	im := make([]float64, nfft)
	for i, v := range z {
		re[i], im[i] = real(v), imag(v)
	}
	NewFFTPlan(nfft).FFT(re, im)
	peakBin := 0
	peakPower := -1.0
	for b := range nfft {
		p := re[b]*re[b] + im[b]*im[b]
		if p > peakPower {
			peakPower = p
			peakBin = b
		}
	}
	b0 := (peakBin - 1 + nfft) % nfft
	b2 := (peakBin + 1) % nfft
	p0 := re[b0]*re[b0] + im[b0]*im[b0]
	p1 := peakPower
	p2 := re[b2]*re[b2] + im[b2]*im[b2]
	delta := 0.0
	if den := p0 - 2*p1 + p2; den != 0 {
		delta = 0.5 * (p0 - p2) / den
	}
	if delta < -0.5 || delta > 0.5 {
		delta = 0
	}
	f0 := (float64(peakBin) + delta) / float64(nfft)
	if f0 >= 0.5 {
		f0 -= 1
	}
	var sumRe, sumIm float64
	for k, v := range z {
		ang := -2 * math.Pi * f0 * float64(k)
		c, s := math.Cos(ang), math.Sin(ang)
		sumRe += real(v)*c - imag(v)*s
		sumIm += real(v)*s + imag(v)*c
	}
	return f0, math.Hypot(sumRe, sumIm) / float64(K)
}

func quantileSorted(vals []float64, q float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	if q <= 0 {
		return vals[0]
	}
	if q >= 1 {
		return vals[len(vals)-1]
	}
	pos := q * float64(len(vals)-1)
	i := int(math.Floor(pos))
	if i >= len(vals)-1 {
		return vals[len(vals)-1]
	}
	f := pos - float64(i)
	return vals[i]*(1-f) + vals[i+1]*f
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func ringCentersSeparated(centers []float64) bool {
	if len(centers) == 2 {
		return centers[0] > 1e-9 && centers[1] > centers[0]*1.4
	}
	if len(centers) == 3 {
		return centers[0] > 1e-9 &&
			centers[1] > centers[0]*1.4 &&
			centers[2] > centers[1]*1.30
	}
	return true
}

func kmeansAmps(amps []float64, k int) ([]float64, []int) {
	n := len(amps)
	labels := make([]int, n)
	if n == 0 || k <= 0 {
		return nil, labels
	}
	sorted := append([]float64(nil), amps...)
	sort.Float64s(sorted)
	qs := []float64{0.10, 0.75}
	if k == 3 {
		qs = []float64{0.05, 0.30, 0.75}
	}
	centers := make([]float64, k)
	for i := range centers {
		centers[i] = quantileSorted(sorted, qs[i])
	}
	for range 25 {
		sums := make([]float64, k)
		counts := make([]int, k)
		for i, a := range amps {
			best := 0
			bestDist := math.Abs(a - centers[0])
			for j := 1; j < k; j++ {
				d := math.Abs(a - centers[j])
				if d < bestDist {
					bestDist, best = d, j
				}
			}
			labels[i] = best
			sums[best] += a
			counts[best]++
		}
		maxMove := 0.0
		for j := range centers {
			if counts[j] > 0 {
				next := sums[j] / float64(counts[j])
				maxMove = math.Max(maxMove, math.Abs(next-centers[j]))
				centers[j] = next
			}
		}
		if maxMove < 1e-9 {
			break
		}
	}
	order := make([]int, k)
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(i, j int) bool { return centers[order[i]] < centers[order[j]] })
	sortedCenters := make([]float64, k)
	remap := make([]int, k)
	for newIdx, oldIdx := range order {
		sortedCenters[newIdx] = centers[oldIdx]
		remap[oldIdx] = newIdx
	}
	for i := range labels {
		labels[i] = remap[labels[i]]
	}
	return sortedCenters, labels
}

func wrapPhase(x float64) float64 {
	for x > math.Pi {
		x -= 2 * math.Pi
	}
	for x < -math.Pi {
		x += 2 * math.Pi
	}
	return x
}

func recoverAPSK(y []complex128, ringCounts []int, rsHz float64) carrierResult {
	K := len(y)
	res := carrierResult{Order: 0, Evm: 1, RelErr: 1}
	for _, c := range ringCounts {
		res.Order += c
	}
	if K < 16 {
		return res
	}
	twoPi := 2 * math.Pi
	fz, _ := toneFrequency(y, 4)
	fc := fz / 4
	// Coarse phase from the lowest-amplitude inner ring.
	amps := make([]float64, K)
	for i, v := range y {
		amps[i] = math.Hypot(real(v), imag(v))
	}
	sortedAmps := append([]float64(nil), amps...)
	sort.Float64s(sortedAmps)
	innerThr := quantileSorted(sortedAmps, 0.08)
	var sumRe, sumIm float64
	for i, v := range y {
		if amps[i] > innerThr || amps[i] <= 0 {
			continue
		}
		ang := -twoPi * fc * float64(i)
		rot := v * complex(math.Cos(ang), math.Sin(ang))
		a := math.Hypot(real(rot), imag(rot))
		if a < 1e-30 {
			continue
		}
		z4 := cpowInt(rot/complex(a, 0), 4)
		sumRe += real(z4)
		sumIm += imag(z4)
	}
	phase0 := 0.0
	if sumRe != 0 || sumIm != 0 {
		phase0 = math.Atan2(sumIm, sumRe) / 4
	}
	var centers []float64
	var labels []int
	var pts []complex128
	var pta []float64
	for iter := range 3 {
		pts = make([]complex128, K)
		pta = make([]float64, K)
		for i, v := range y {
			ang := twoPi*fc*float64(i) + phase0
			rot := complex(math.Cos(ang), -math.Sin(ang))
			p := v * rot
			pts[i] = p
			pta[i] = math.Hypot(real(p), imag(p))
		}
		centers, labels = kmeansAmps(pta, len(ringCounts))
		if iter == 2 {
			break
		}
		var wsum, ksum, rsum, kksum, krsum float64
		for i, p := range pts {
			a := pta[i]
			if a <= 1e-30 {
				continue
			}
			r := labels[i]
			step := twoPi / float64(ringCounts[r])
			th := math.Atan2(imag(p), real(p))
			idx := math.Round(th / step)
			err := wrapPhase(th - idx*step)
			w := a * a
			kf := float64(i)
			wsum += w
			ksum += w * kf
			rsum += w * err
			kksum += w * kf * kf
			krsum += w * kf * err
		}
		if wsum <= 0 {
			break
		}
		meanK := ksum / wsum
		meanR := rsum / wsum
		den := kksum - ksum*ksum/wsum
		if den <= 1e-12 {
			break
		}
		slope := (krsum - ksum*rsum/wsum) / den
		intercept := meanR - slope*meanK
		fc += slope / twoPi
		phase0 += intercept
	}
	// Final normalized points and ideal-grid evaluation.
	var psum float64
	for _, p := range pts {
		psum += real(p)*real(p) + imag(p)*imag(p)
	}
	rms := math.Sqrt(psum / float64(K))
	if rms < 1e-30 {
		rms = 1e-30
	}
	meanAmp := 0.0
	for _, a := range pta {
		meanAmp += a
	}
	meanAmp /= float64(K)
	normCenters := make([]float64, len(centers))
	for i, c := range centers {
		normCenters[i] = c / rms
	}
	Msum := res.Order
	counts := make([]int, Msum)
	points := make([]complex128, 0, K)
	var sumEvm2, sumRel2 float64
	nEval := 0
	ringOffset := 0
	for r, npts := range ringCounts {
		step := twoPi / float64(npts)
		rr := normCenters[r]
		for i, p := range pts {
			if labels[i] != r || pta[i] < meanAmp*0.1 {
				continue
			}
			yn := complex(real(p)/rms, imag(p)/rms)
			th := math.Atan2(imag(yn), real(yn))
			idx := math.Round(th / step)
			idealAng := idx * step
			ideal := complex(rr*math.Cos(idealAng), rr*math.Sin(idealAng))
			dr := real(yn) - real(ideal)
			di := imag(yn) - imag(ideal)
			sumEvm2 += dr*dr + di*di
			err := wrapPhase(th - idealAng)
			relStep := err / step
			sumRel2 += relStep * relStep
			bin := int(idx) % npts
			if bin < 0 {
				bin += npts
			}
			bin += ringOffset
			counts[bin]++
			points = append(points, yn)
			nEval++
		}
		ringOffset += npts
	}
	if nEval == 0 {
		return res
	}
	n := float64(nEval)
	res.Points = points
	res.Counts = counts
	res.Evm = math.Sqrt(sumEvm2 / n)
	res.RelErr = math.Sqrt(sumRel2 / n)
	res.OffsetHz = fc * rsHz
	res.Valid = true
	minCount := nEval / 100
	if minCount < 1 {
		minCount = 1
	}
	used := 0
	for _, c := range counts {
		if c >= minCount {
			used++
		}
	}
	res.Used = used
	res.Valid = used == Msum
	res.RingSepOK = ringCentersSeparated(centers)
	return res
}

func detectCW(x []complex128, fs float64) (*Constellation, bool) {
	N := len(x)
	if N < 256 || fs <= 0 {
		return nil, false
	}
	nfft := nextPow2(N)
	re := make([]float64, nfft)
	im := make([]float64, nfft)
	for i, v := range x {
		w := 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(N-1))
		re[i] = real(v) * w
		im[i] = imag(v) * w
	}
	NewFFTPlan(nfft).FFT(re, im)
	power := func(b int) float64 { return re[b]*re[b] + im[b]*im[b] }
	var total float64
	peakBin := 0
	peakPower := -1.0
	for b := range nfft {
		p := power(b)
		total += p
		if p > peakPower {
			peakPower, peakBin = p, b
		}
	}
	if total <= 0 || peakPower <= 0 {
		return nil, false
	}
	var band float64
	for d := -5; d <= 5; d++ {
		band += power((peakBin + d + nfft) % nfft)
	}
	frac := band / total
	if frac < constellationCWThreshold {
		return nil, false
	}
	delta := 0.0
	b0 := (peakBin - 1 + nfft) % nfft
	b2 := (peakBin + 1) % nfft
	if den := power(b0) - 2*peakPower + power(b2); den != 0 {
		delta = 0.5 * (power(b0) - power(b2)) / den
	}
	if delta < -0.5 || delta > 0.5 {
		delta = 0
	}
	f0 := (float64(peakBin) + delta) / float64(nfft)
	if f0 >= 0.5 {
		f0 -= 1
	}
	// Normalize carrier phase so the CW point sits at +I.
	var sr, si float64
	for n, v := range x {
		ang := -2 * math.Pi * f0 * float64(n)
		rot := v * complex(math.Cos(ang), math.Sin(ang))
		sr += real(rot)
		si += imag(rot)
	}
	phase0 := math.Atan2(si, sr)
	var psum float64
	for _, v := range x {
		psum += real(v)*real(v) + imag(v)*imag(v)
	}
	rms := math.Sqrt(psum / float64(N))
	if rms < 1e-30 {
		return nil, false
	}
	stride := N / 1024
	if stride < 1 {
		stride = 1
	}
	pts := make([]complex128, 0, N/stride+1)
	for n := 0; n < N; n += stride {
		ang := 2*math.Pi*f0*float64(n) + phase0
		rot := complex(math.Cos(ang), -math.Sin(ang))
		pts = append(pts, x[n]*rot/complex(rms, 0))
	}
	quality := clamp01(frac)
	return &Constellation{
		Points:     pts,
		Modulation: "CW",
		Order:      1,
		Quality:    quality,
		Evm:        0,
		RelErr:     0,
		Counts:     []int{len(pts)},
		OffsetHz:   f0 * fs,
		Symbols:    N,
		ModMode:    "cw",
	}, true
}

func evaluateModOrder(symbols []complex128, order int, rsHz float64) carrierResult {
	switch order {
	case 16:
		return recoverAPSK(symbols, []int{4, 12}, rsHz)
	case 32:
		return recoverAPSK(symbols, []int{4, 12, 16}, rsHz)
	default:
		rotated, offsetHz := recoverPoints(symbols, order, rsHz)
		return evaluatePoints(rotated, order, offsetHz)
	}
}

func candidateUsable(c carrierResult, order int) bool {
	if !c.Valid {
		return false
	}
	return order < 16 || c.RingSepOK
}

func mismatchLikely(selected, alt carrierResult) bool {
	if alt.Order == selected.Order {
		return false
	}
	if alt.Evm < selected.Evm*constellationMismatchMargin {
		return true
	}
	if alt.Order < selected.Order && alt.Evm <= selected.Evm*constellationMismatchEqual {
		return true
	}
	if !selected.Valid && alt.Order < selected.Order {
		return true
	}
	return !selected.Valid && alt.Evm <= selected.Evm*constellationMismatchInvalid
}

func recoverPoints(y []complex128, M int, rsHz float64) ([]complex128, float64) {
	K := len(y)
	if K < 16 {
		return nil, 0
	}
	var psum float64
	for _, v := range y {
		psum += real(v)*real(v) + imag(v)*imag(v)
	}
	rms := math.Sqrt(psum / float64(K))
	if rms < 1e-30 {
		rms = 1e-30
	}
	z := make([]complex128, K)
	for i, v := range y {
		z[i] = cpowInt(v/complex(rms, 0), M)
	}
	nfft := nextPow2(2 * K)
	re := make([]float64, nfft)
	im := make([]float64, nfft)
	for i, v := range z {
		re[i], im[i] = real(v), imag(v)
	}
	NewFFTPlan(nfft).FFT(re, im)
	peakBin := 0
	peakPower := -1.0
	for b := range nfft {
		p := re[b]*re[b] + im[b]*im[b]
		if p > peakPower {
			peakPower = p
			peakBin = b
		}
	}
	f0 := float64(peakBin) / float64(nfft)
	if f0 >= 0.5 {
		f0 -= 1
	}
	twoPi := 2 * math.Pi
	var adjRe, adjIm float64
	prev := complex(0, 0)
	for k := range K {
		ang := -twoPi * f0 * float64(k)
		rot := complex(math.Cos(ang), math.Sin(ang))
		z1 := z[k] * rot
		if k > 0 {
			prod := z1 * complex(real(prev), -imag(prev))
			adjRe += real(prod)
			adjIm += imag(prod)
		}
		prev = z1
	}
	if adjRe != 0 || adjIm != 0 {
		f0 += math.Atan2(adjIm, adjRe) / twoPi
	}
	prefix := make([]complex128, K+1)
	for k := range K {
		ang := -twoPi * f0 * float64(k)
		z2 := z[k] * complex(math.Cos(ang), math.Sin(ang))
		prefix[k+1] = prefix[k] + z2
	}
	half := constellationTrackWidth / 2
	ptsNorm := make([]complex128, K)
	for k, v := range y {
		lo := k - half
		if lo < 0 {
			lo = 0
		}
		hi := k + half + 1
		if hi > K {
			hi = K
		}
		cs := prefix[hi] - prefix[lo]
		phase := math.Atan2(imag(cs), real(cs)) / float64(M)
		ang := twoPi*(f0/float64(M))*float64(k) + phase
		rot := complex(math.Cos(ang), -math.Sin(ang))
		ptsNorm[k] = v * rot
	}
	return ptsNorm, (f0 / float64(M)) * rsHz
}

func evaluatePoints(ptsNorm []complex128, M int, offsetHz float64) carrierResult {
	K := len(ptsNorm)
	res := carrierResult{Order: M, OffsetHz: offsetHz, Evm: 1, RelErr: 1}
	if K < 16 {
		return res
	}
	meanAmp := 0.0
	for _, v := range ptsNorm {
		meanAmp += math.Hypot(real(v), imag(v))
	}
	meanAmp /= float64(K)
	thr := meanAmp * 0.15
	pts := make([]complex128, 0, K)
	for _, v := range ptsNorm {
		if math.Hypot(real(v), imag(v)) > thr {
			pts = append(pts, v)
		}
	}
	if len(pts) < 16 {
		pts = ptsNorm
	}
	var rmsNorm float64
	for _, v := range pts {
		rmsNorm += real(v)*real(v) + imag(v)*imag(v)
	}
	rmsNorm = math.Sqrt(rmsNorm / float64(len(pts)))
	if rmsNorm < 1e-30 {
		rmsNorm = 1e-30
	}
	twoPi := 2 * math.Pi
	step := twoPi / float64(M)
	counts := make([]int, M)
	var sumErr2, sumEvm2 float64
	normalized := make([]complex128, len(pts))
	for i, v := range pts {
		yn := v / complex(rmsNorm, 0)
		normalized[i] = yn
		th := math.Atan2(imag(yn), real(yn))
		idx := int(math.Round(th / step))
		bin := idx % M
		if bin < 0 {
			bin += M
		}
		counts[bin]++
		err := th - float64(idx)*step
		for err > math.Pi {
			err -= twoPi
		}
		for err < -math.Pi {
			err += twoPi
		}
		sumErr2 += err * err
		idealAng := float64(idx) * step
		dr := real(yn) - math.Cos(idealAng)
		di := imag(yn) - math.Sin(idealAng)
		sumEvm2 += dr*dr + di*di
	}
	res.Points = normalized
	res.Counts = counts
	n := float64(len(pts))
	res.RelErr = math.Sqrt(sumErr2/n) / step
	res.Evm = math.Sqrt(sumEvm2 / n)
	used := 0
	minCount := len(pts) / 100
	if minCount < 1 {
		minCount = 1
	}
	for _, c := range counts {
		if c >= minCount {
			used++
		}
	}
	res.Used = used
	res.Valid = used == M
	return res
}

func AnalyzeConstellation(raw []byte, fs float64, format SampleFormat, modMode string, symbolRateHint float64) (*Constellation, error) {
	if fs <= 0 {
		return nil, fmt.Errorf("sample rate must be > 0")
	}
	mode, err := normalizeModMode(modMode)
	if err != nil {
		return nil, err
	}
	x := decodeComplex(raw, format)
	if len(x) < 256 {
		return nil, fmt.Errorf("not enough IQ samples for constellation")
	}
	removeMean(x)
	rateAuto := symbolRateHint <= 0
	if mode == "cw" {
		if cw, ok := detectCW(x, fs); ok {
			cw.ModMode = mode
			cw.RateAuto = rateAuto
			return cw, nil
		}
		return nil, fmt.Errorf("CW carrier not detected")
	}
	rsUse := symbolRateHint
	direct := false
	if rateAuto {
		rs, ok := estimateSymbolRate(x, fs)
		if !ok || rs >= 0.9*fs {
			direct = true
			rsUse = fs
		} else {
			rsUse = rs
		}
	} else {
		if rsUse <= 0 || rsUse > fs {
			return nil, fmt.Errorf("symbol rate must be in (0, sample rate]")
		}
		if rsUse >= 0.9*fs {
			direct = true
			rsUse = fs
		}
	}
	var symbols []complex128
	measuredRs := rsUse
	sps := 1.0
	if direct {
		n := len(x)
		if n > constellationMaxSyms {
			start := (n - constellationMaxSyms) / 2
			n = constellationMaxSyms
			symbols = append([]complex128(nil), x[start:start+n]...)
		} else {
			symbols = append([]complex128(nil), x...)
		}
		measuredRs = fs
	} else {
		initRRC()
		spsRaw := fs / rsUse
		tau := estimateTimingOffset(x, fs, rsUse)
		symbols = matchedFilterSymbols(x, spsRaw, tau, constellationMaxSyms)
		if len(symbols) < 16 {
			return nil, fmt.Errorf("not enough symbols for constellation")
		}
		measuredRs = rsUse
		sps = spsRaw
	}
	if len(symbols) < 16 {
		return nil, fmt.Errorf("not enough symbols for constellation")
	}
	selectedOrder := modOrder(mode)
	best := evaluateModOrder(symbols, selectedOrder, measuredRs)
	hint := ""
	var alt carrierResult
	haveAlt := false
	for _, order := range []int{2, 4, 8, 16, 32} {
		if order == selectedOrder {
			continue
		}
		c := evaluateModOrder(symbols, order, measuredRs)
		if !candidateUsable(c, order) {
			continue
		}
		if !haveAlt || c.Evm < alt.Evm {
			alt, haveAlt = c, true
		}
	}
	if haveAlt && mismatchLikely(best, alt) {
		hint = modulationName(alt.Order)
	}
	quality := clamp01(1 - best.Evm/constellationQualityFloor)
	if hint != "" {
		quality *= 0.5
	}
	if !best.Valid {
		quality *= 0.5
	}
	snrDB := 0.0
	if best.Evm > 1e-6 {
		snrDB = -20 * math.Log10(best.Evm)
	}
	snrDB = math.Min(constellationMaxSnrDB, math.Max(0, snrDB))
	return &Constellation{
		Points:       best.Points,
		Modulation:   modulationName(best.Order),
		Order:        best.Order,
		Hint:         hint,
		Quality:      quality,
		Evm:          best.Evm,
		SnrDB:        snrDB,
		RelErr:       best.RelErr,
		Counts:       best.Counts,
		SymbolRateHz: measuredRs,
		OffsetHz:     best.OffsetHz,
		Sps:          sps,
		Symbols:      len(symbols),
		Direct:       direct,
		ModMode:      mode,
		RateAuto:     rateAuto,
	}, nil
}

func constellationModcodText(modMode, codeRate string, c *Constellation) string {
	if c != nil && c.Order == 1 {
		return "CW"
	}
	mod := modulationName(modOrder(modMode))
	if mod == "CW" {
		return mod
	}
	if codeRate == "" {
		return mod + " ?"
	}
	return mod + " " + codeRate
}
