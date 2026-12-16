package main

import (
	"fmt"
	"math"
	"strings"
)

const (
	constellationMaxSyms    = 2048
	constellationRrcAlpha   = 0.35
	constellationRrcSpan    = 8
	constellationRrcRes     = 256
	constellationTrackWidth = 3
)

var (
	constellationModeList = []string{"auto", "qpsk", "8psk", "bpsk"}
	codeRateList          = []string{"", "1/4", "1/3", "2/5", "1/2", "3/5", "2/3", "3/4", "4/5", "5/6", "8/9", "9/10"}
	rrcLUT                []float64
)

type Constellation struct {
	Points       []complex128 // normalized RMS radius 1
	Order        int          // 2, 4 or 8
	Auto         bool
	Confidence   float64
	Evm          float64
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
	case "", "auto":
		return "auto", nil
	case "bpsk", "2psk":
		return "bpsk", nil
	case "qpsk", "4psk":
		return "qpsk", nil
	case "8psk":
		return "8psk", nil
	default:
		return "", fmt.Errorf("unknown modulation %q (use auto, bpsk, qpsk or 8psk)", s)
	}
}

func parseModcod(s string) (string, string, error) {
	s = strings.TrimSpace(s)
	if s == "" || strings.EqualFold(s, "auto") {
		return "auto", "", nil
	}
	idx := strings.IndexAny(s, "- ")
	if idx < 0 {
		return "", "", fmt.Errorf("invalid modcod %q (use MOD-RATE, e.g. qpsk-1/4)", s)
	}
	mod, err := normalizeModMode(s[:idx])
	if err != nil || mod == "auto" {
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
	case "bpsk":
		return 2
	case "qpsk":
		return 4
	case "8psk":
		return 8
	default:
		return 0
	}
}

func pskName(order int) string {
	switch order {
	case 2:
		return "BPSK"
	case 4:
		return "QPSK"
	case 8:
		return "8PSK"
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
	if kgen > maxSyms+80 {
		kgen = maxSyms + 80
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
	Points   []complex128
	Evm      float64
	RelErr   float64
	Counts   []int
	OffsetHz float64
	Order    int
	Valid    bool
	Used     int
}

func phaseCoherence(y []complex128, M int) float64 {
	K := len(y)
	if K < 16 {
		return 0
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
	return math.Hypot(sumRe, sumIm) / float64(K)
}

func selectCarrierOrder(y []complex128) int {
	bestM := 2
	bestC := phaseCoherence(y, bestM)
	for _, M := range []int{4, 8} {
		c := phaseCoherence(y, M)
		if c > bestC*1.15+0.005 {
			bestM, bestC = M, c
		}
	}
	return bestM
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
	rsUse := symbolRateHint
	rateAuto := symbolRateHint <= 0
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
	trackOrder := selectCarrierOrder(symbols)
	rotated, offsetHz := recoverPoints(symbols, trackOrder, measuredRs)
	evalOrder := trackOrder
	if mode != "auto" {
		evalOrder = modOrder(mode)
	}
	best := evaluatePoints(rotated, evalOrder, offsetHz)
	conf := 1 - best.RelErr/0.25
	if conf < 0 {
		conf = 0
	}
	if conf > 1 {
		conf = 1
	}
	return &Constellation{
		Points:       best.Points,
		Order:        best.Order,
		Auto:         mode == "auto",
		Confidence:   conf,
		Evm:          best.Evm,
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
	if modMode == "auto" {
		if c == nil {
			return "AUTO"
		}
		mod := pskName(c.Order)
		if codeRate != "" {
			return mod + " " + codeRate + " (mod auto)"
		}
		return "AUTO → " + mod
	}
	mod := pskName(modOrder(modMode))
	if codeRate == "" {
		return mod + " ?"
	}
	return mod + " " + codeRate
}
