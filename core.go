package main

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	usbURI         = "ip:192.168.2.1"
	hackrfURI      = "hackrf"
	deviceAntsdr   = "antsdr"
	deviceHackrf   = "hackrf"
	shapeFormat    = "antsdr-shape-v1"
	fftSize        = 4096
	blockSamples   = 131072 // complex samples per streamed block
	smoothBins     = 5
	fullScale      = 2048.0
	maxSavedPoints = 1024
)

type SampleFormat int

const (
	SampleSC16 SampleFormat = iota
	SampleCS8
)

type Metrics struct {
	LevelDB        float64
	PowerDB        float64
	NoiseDB        float64
	SnrDB          float64
	CenterOffsetHz float64
	Width3Hz       *float64
	Width6Hz       *float64
	Width10Hz      *float64
	Width20Hz      *float64
	Obw99Hz        *float64
}

type Analysis struct {
	FreqHz     []float64 // baseband offset from RX LO, Hz (ascending)
	SpectrumDB []float64 // PSD density dBFS/Hz
	Metrics    Metrics
}

type Shape struct {
	Format         string    `json:"format"`
	CreatedUnix    int64     `json:"created_unix"`
	CenterHz       float64   `json:"center_hz"`
	SampleRateHz   float64   `json:"sample_rate_hz"`
	TrackBwHz      float64   `json:"track_bw_hz"`
	GainDB         *float64  `json:"gain_db,omitempty"`
	FftSize        int       `json:"fft_size"`
	LevelDB        float64   `json:"level_db"`
	PowerDB        float64   `json:"power_db"`
	NoiseDB        float64   `json:"noise_db"`
	SnrDB          float64   `json:"snr_db"`
	CenterOffsetHz float64   `json:"center_offset_hz"`
	Width3Hz       *float64  `json:"width_3db_hz"`
	Width6Hz       *float64  `json:"width_6db_hz"`
	Width10Hz      *float64  `json:"width_10db_hz"`
	Width20Hz      *float64  `json:"width_20db_hz"`
	Obw99Hz        *float64  `json:"obw99_hz"`
	FreqOffsetHz   []float64 `json:"freq_offset_hz"`
	SpectrumDB     []float64 `json:"spectrum_db"`
	URI            string    `json:"uri,omitempty"`
	Label          string    `json:"label,omitempty"`
}

type ShapeEntry struct {
	Path  string
	Shape Shape
}

type Analyzer struct {
	plan   *FFTPlan
	win    []float64
	winSum float64
	re, im []float64
	acc    []float64
	shift  []float64
	freq   []float64
}

func NewAnalyzer(nfft int) *Analyzer {
	a := &Analyzer{
		plan: NewFFTPlan(nfft),
		win:  make([]float64, nfft),
		re:   make([]float64, nfft),
		im:   make([]float64, nfft),
		acc:  make([]float64, nfft),
	}
	for i := range a.win {
		a.win[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(nfft-1))
		a.winSum += a.win[i] * a.win[i]
	}
	a.shift = make([]float64, nfft)
	a.freq = make([]float64, nfft)
	return a
}

// AnalyzeRaw parses raw interleaved IQ (SC16 LE for ANTSDR, CS8 for HackRF)
// and returns a tracked PSD.
func (a *Analyzer) AnalyzeRaw(raw []byte, fs, trackBw float64, format SampleFormat) (*Analysis, error) {
	nfft := a.plan.N
	bytesPerSample := 4
	if format == SampleCS8 {
		bytesPerSample = 2
	}
	totalSamples := len(raw) / bytesPerSample
	segs := totalSamples / nfft
	if segs == 0 {
		return nil, fmt.Errorf("not enough samples for one FFT")
	}
	df := fs / float64(nfft)
	for i := range a.acc {
		a.acc[i] = 0
	}
	for seg := range segs {
		base := seg * nfft * bytesPerSample
		var sumI, sumQ float64
		for i := range nfft {
			var iv, qv float64
			if format == SampleCS8 {
				off := base + i*2
				iv = float64(int8(raw[off])) * 16
				qv = float64(int8(raw[off+1])) * 16
			} else {
				off := base + i*4
				iv = float64(int16(binary.LittleEndian.Uint16(raw[off : off+2])))
				qv = float64(int16(binary.LittleEndian.Uint16(raw[off+2 : off+4])))
			}
			a.re[i] = iv
			a.im[i] = qv
			sumI += iv
			sumQ += qv
		}
		meanI := sumI / float64(nfft)
		meanQ := sumQ / float64(nfft)
		for i := range nfft {
			a.re[i] = (a.re[i] - meanI) * a.win[i]
			a.im[i] = (a.im[i] - meanQ) * a.win[i]
		}
		a.plan.FFT(a.re, a.im)
		for k := range nfft {
			a.acc[k] += a.re[k]*a.re[k] + a.im[k]*a.im[k]
		}
	}
	norm := float64(segs) * float64(nfft) * a.winSum * fullScale * fullScale * df
	half := nfft / 2
	for j := range nfft {
		k := (j + half) % nfft
		a.shift[j] = a.acc[k] / norm
		a.freq[j] = float64(j-half) * df
	}

	// Limit to the tracking band and smooth linear PSD with edge clamping.
	lo := sort.SearchFloat64s(a.freq, -trackBw/2)
	hi := sort.Search(len(a.freq), func(i int) bool { return a.freq[i] > trackBw/2 })
	if hi-lo < 16 {
		return nil, fmt.Errorf("tracking bandwidth too narrow for FFT resolution")
	}
	trackFreq := make([]float64, hi-lo)
	trackLin := make([]float64, hi-lo)
	copy(trackFreq, a.freq[lo:hi])
	copy(trackLin, a.shift[lo:hi])
	smoothEdgeClamped(trackLin, smoothBins)
	trackDB := make([]float64, len(trackLin))
	for i, v := range trackLin {
		trackDB[i] = 10 * math.Log10(v+1e-300)
	}

	edge := len(trackDB) / 10
	if edge < 1 {
		edge = 1
	}
	edgeVals := make([]float64, 0, 2*edge)
	edgeVals = append(edgeVals, trackDB[:edge]...)
	edgeVals = append(edgeVals, trackDB[len(trackDB)-edge:]...)
	noiseDB := median(edgeVals)
	noiseLin := math.Pow(10, noiseDB/10)

	peakDB := trackDB[0]
	peakIdx := 0
	for i, v := range trackDB {
		if v > peakDB {
			peakDB = v
			peakIdx = i
		}
	}
	m := Metrics{LevelDB: peakDB, NoiseDB: noiseDB, SnrDB: peakDB - noiseDB}
	bounds := map[int][2]int{}
	widthPtrs := map[int]**float64{3: &m.Width3Hz, 6: &m.Width6Hz, 10: &m.Width10Hz, 20: &m.Width20Hz}
	for _, level := range []int{3, 6, 10, 20} {
		thr := peakDB - float64(level)
		if thr <= noiseDB+1.0 {
			continue
		}
		l := peakIdx
		for l > 0 && trackDB[l-1] >= thr {
			l--
		}
		r := peakIdx
		for r < len(trackDB)-1 && trackDB[r+1] >= thr {
			r++
		}
		w := trackFreq[r] - trackFreq[l]
		*widthPtrs[level] = &w
		bounds[level] = [2]int{l, r}
	}
	if b, ok := bounds[3]; ok {
		m.CenterOffsetHz = 0.5 * (trackFreq[b[0]] + trackFreq[b[1]])
	} else {
		var sumF, sumP float64
		for i := range trackLin {
			net := trackLin[i] - noiseLin
			if net > 0 {
				sumF += trackFreq[i] * net
				sumP += net
			}
		}
		if sumP > 0 {
			m.CenterOffsetHz = sumF / sumP
		} else {
			m.CenterOffsetHz = trackFreq[peakIdx]
		}
	}

	net := make([]float64, len(trackLin))
	var totalPower, cumPower float64
	for i, v := range trackLin {
		n := v - noiseLin
		if n < 0 {
			n = 0
		}
		net[i] = n
		totalPower += n
	}
	if totalPower > 0 {
		powerLin := totalPower * df
		m.PowerDB = 10 * math.Log10(powerLin+1e-300)
		iLo, iHi := 0, len(net)-1
		for i, n := range net {
			cumPower += n
			if cumPower >= 0.005*totalPower {
				iLo = i
				break
			}
		}
		cumPower = 0
		for i, n := range net {
			cumPower += n
			if cumPower >= 0.995*totalPower {
				iHi = i
				break
			}
		}
		obw := trackFreq[iHi] - trackFreq[iLo]
		m.Obw99Hz = &obw
	} else {
		m.PowerDB = -300
	}

	return &Analysis{FreqHz: trackFreq, SpectrumDB: trackDB, Metrics: m}, nil
}

func smoothEdgeClamped(v []float64, width int) {
	if width <= 1 || len(v) == 0 {
		return
	}
	if width%2 == 0 {
		width++
	}
	half := width / 2
	out := make([]float64, len(v))
	for i := range v {
		var sum float64
		for d := -half; d <= half; d++ {
			j := i + d
			if j < 0 {
				j = 0
			} else if j >= len(v) {
				j = len(v) - 1
			}
			sum += v[j]
		}
		out[i] = sum / float64(width)
	}
	copy(v, out)
}

func median(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	c := append([]float64(nil), v...)
	sort.Float64s(c)
	n := len(c)
	if n%2 == 1 {
		return c[n/2]
	}
	return 0.5 * (c[n/2-1] + c[n/2])
}

func (a *Analysis) ToShape(centerHz, rateHz, trackBwHz float64, gain *float64, uri string, created int64) Shape {
	f, db := downsample(a.FreqHz, a.SpectrumDB, maxSavedPoints)
	return Shape{
		Format:         shapeFormat,
		CreatedUnix:    created,
		CenterHz:       centerHz,
		SampleRateHz:   rateHz,
		TrackBwHz:      trackBwHz,
		GainDB:         gain,
		FftSize:        fftSize,
		LevelDB:        a.Metrics.LevelDB,
		PowerDB:        a.Metrics.PowerDB,
		NoiseDB:        a.Metrics.NoiseDB,
		SnrDB:          a.Metrics.SnrDB,
		CenterOffsetHz: a.Metrics.CenterOffsetHz,
		Width3Hz:       a.Metrics.Width3Hz,
		Width6Hz:       a.Metrics.Width6Hz,
		Width10Hz:      a.Metrics.Width10Hz,
		Width20Hz:      a.Metrics.Width20Hz,
		Obw99Hz:        a.Metrics.Obw99Hz,
		FreqOffsetHz:   f,
		SpectrumDB:     db,
		URI:            uri,
	}
}

func downsample(freq, db []float64, maxPoints int) ([]float64, []float64) {
	if len(freq) <= maxPoints {
		return append([]float64(nil), freq...), append([]float64(nil), db...)
	}
	outF := make([]float64, maxPoints)
	outDB := make([]float64, maxPoints)
	for i := range maxPoints {
		start := i * len(freq) / maxPoints
		end := (i + 1) * len(freq) / maxPoints
		if end <= start {
			end = start + 1
		}
		if end > len(freq) {
			end = len(freq)
		}
		var sf, sp float64
		for j := start; j < end; j++ {
			sf += freq[j]
			sp += math.Pow(10, db[j]/10)
		}
		n := float64(end - start)
		outF[i] = sf / n
		outDB[i] = 10 * math.Log10(sp/n+1e-300)
	}
	return outF, outDB
}

func normalizeURI(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if !strings.Contains(s, ":") {
		return "ip:" + s
	}
	return s
}

func SaveShape(path string, s Shape) error {
	if len(s.FreqOffsetHz) != len(s.SpectrumDB) || len(s.FreqOffsetHz) < 2 {
		return fmt.Errorf("invalid shape spectrum")
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".antsdr-shape-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

func LoadShape(path string) (Shape, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Shape{}, err
	}
	var s Shape
	if err := json.Unmarshal(data, &s); err != nil {
		return Shape{}, err
	}
	if s.Format != shapeFormat {
		return Shape{}, fmt.Errorf("unsupported format %q", s.Format)
	}
	if len(s.FreqOffsetHz) != len(s.SpectrumDB) || len(s.FreqOffsetHz) < 2 {
		return Shape{}, fmt.Errorf("invalid spectrum arrays")
	}
	for i := 1; i < len(s.FreqOffsetHz); i++ {
		if s.FreqOffsetHz[i] <= s.FreqOffsetHz[i-1] {
			return Shape{}, fmt.Errorf("spectrum frequencies are not ascending")
		}
	}
	return s, nil
}

func ListShapes(dir string) []ShapeEntry {
	matches, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	entries := make([]ShapeEntry, 0, len(matches))
	for _, p := range matches {
		s, err := LoadShape(p)
		if err != nil {
			continue
		}
		entries = append(entries, ShapeEntry{Path: p, Shape: s})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Shape.CreatedUnix != entries[j].Shape.CreatedUnix {
			return entries[i].Shape.CreatedUnix < entries[j].Shape.CreatedUnix
		}
		return entries[i].Path < entries[j].Path
	})
	return entries
}

type CompareResult struct {
	Base       Shape
	Other      Shape
	DeltaLevel float64
	DeltaPower float64
	DeltaSNR   float64
	BaseR      *float64
	OtherR     *float64
	DeltaR     *float64
	ShapeRMS   float64
	ShapeMax   float64
}

func RolloffIdx(s Shape) *float64 {
	if s.Width3Hz == nil || s.Width10Hz == nil || *s.Width3Hz <= 0 {
		return nil
	}
	r := *s.Width10Hz / *s.Width3Hz
	return &r
}

func normCurve(s Shape) (x, y []float64) {
	n := len(s.FreqOffsetHz)
	x = make([]float64, n)
	y = make([]float64, n)
	maxDB := s.SpectrumDB[0]
	for _, v := range s.SpectrumDB {
		if v > maxDB {
			maxDB = v
		}
	}
	for i := range n {
		x[i] = s.FreqOffsetHz[i] - s.CenterOffsetHz
		y[i] = s.SpectrumDB[i] - maxDB
	}
	return x, y
}

func interp(xs, ys []float64, x float64) float64 {
	i := sort.SearchFloat64s(xs, x)
	if i <= 0 {
		return ys[0]
	}
	if i >= len(xs) {
		return ys[len(ys)-1]
	}
	x0, x1 := xs[i-1], xs[i]
	t := (x - x0) / (x1 - x0)
	return ys[i-1] + t*(ys[i]-ys[i-1])
}

func ShapeDiffCurve(a, b Shape, n int) (xs, diff []float64) {
	xa, ya := normCurve(a)
	xb, yb := normCurve(b)
	lo := math.Max(xa[0], xb[0])
	hi := math.Min(xa[len(xa)-1], xb[len(xb)-1])
	if hi <= lo || n < 2 {
		return nil, nil
	}
	xs = make([]float64, n)
	diff = make([]float64, n)
	for i := range n {
		x := lo + (hi-lo)*float64(i)/float64(n-1)
		xs[i] = x
		diff[i] = interp(xb, yb, x) - interp(xa, ya, x)
	}
	return xs, diff
}

func CompareShapes(base, other Shape) CompareResult {
	r := CompareResult{
		Base:       base,
		Other:      other,
		DeltaLevel: other.LevelDB - base.LevelDB,
		DeltaPower: other.PowerDB - base.PowerDB,
		DeltaSNR:   other.SnrDB - base.SnrDB,
		BaseR:      RolloffIdx(base),
		OtherR:     RolloffIdx(other),
	}
	if r.BaseR != nil && r.OtherR != nil {
		d := *r.OtherR - *r.BaseR
		r.DeltaR = &d
	}
	_, diff := ShapeDiffCurve(base, other, 256)
	if len(diff) > 0 {
		var sum, mx float64
		for _, d := range diff {
			sum += d * d
			if math.Abs(d) > mx {
				mx = math.Abs(d)
			}
		}
		r.ShapeRMS = math.Sqrt(sum / float64(len(diff)))
		r.ShapeMax = mx
	} else {
		r.ShapeRMS = math.NaN()
		r.ShapeMax = math.NaN()
	}
	return r
}

func fmtPtr(v *float64, scale float64, digits int) string {
	if v == nil {
		return "n/a"
	}
	return fmt.Sprintf("%.*f", digits, *v/scale)
}
