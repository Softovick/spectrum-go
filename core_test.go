package main

import (
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestFFTToneBin(t *testing.T) {
	const n = 1024
	plan := NewFFTPlan(n)
	re := make([]float64, n)
	im := make([]float64, n)
	const bin = 37
	for i := range n {
		a := 2 * math.Pi * bin * float64(i) / float64(n)
		re[i] = math.Cos(a)
		im[i] = math.Sin(a)
	}
	plan.FFT(re, im)
	best, bestP := 0, 0.0
	for i := range n {
		p := re[i]*re[i] + im[i]*im[i]
		if p > bestP {
			bestP, best = p, i
		}
	}
	if best != bin {
		t.Fatalf("peak bin = %d, want %d", best, bin)
	}
	if math.Abs(bestP-float64(n*n)) > 1 {
		t.Fatalf("peak power = %v, want %d", bestP, n*n)
	}
}

func TestAnalyzeTone(t *testing.T) {
	const (
		rate   = 20e6
		nfft   = 4096
		blocks = 8
	)
	const toneHz = 1e6
	a := NewAnalyzer(nfft)
	raw := make([]byte, blocks*nfft*4)
	for i := range blocks * nfft {
		ph := 2 * math.Pi * toneHz * float64(i) / rate
		iv := int16(1000 * math.Cos(ph))
		qv := int16(1000 * math.Sin(ph))
		off := i * 4
		raw[off] = byte(uint16(iv))
		raw[off+1] = byte(uint16(iv) >> 8)
		raw[off+2] = byte(uint16(qv))
		raw[off+3] = byte(uint16(qv) >> 8)
	}
	an, err := a.AnalyzeRaw(raw, rate, 4e6, SampleSC16)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(an.Metrics.CenterOffsetHz-toneHz) > 20e3 {
		t.Fatalf("center = %v, want ~%v", an.Metrics.CenterOffsetHz, toneHz)
	}
	if an.Metrics.SnrDB < 30 {
		t.Fatalf("SNR = %v dB, want > 30", an.Metrics.SnrDB)
	}
	if an.Metrics.PowerDB < -10 || an.Metrics.PowerDB > 10 {
		t.Fatalf("power = %v dBFS, want around 0", an.Metrics.PowerDB)
	}
	if an.Metrics.Width3Hz == nil {
		t.Fatal("width3 missing for strong tone")
	}
}

func TestAnalyzeHackrfTone(t *testing.T) {
	const (
		rate   = 20e6
		nfft   = 4096
		blocks = 8
	)
	const toneHz = 1e6
	a := NewAnalyzer(nfft)
	raw := make([]byte, blocks*nfft*2)
	for i := range blocks * nfft {
		ph := 2 * math.Pi * toneHz * float64(i) / rate
		iv := int8(64 * math.Cos(ph))
		qv := int8(64 * math.Sin(ph))
		off := i * 2
		raw[off] = byte(iv)
		raw[off+1] = byte(qv)
	}
	an, err := a.AnalyzeRaw(raw, rate, 4e6, SampleCS8)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(an.Metrics.CenterOffsetHz-toneHz) > 20e3 {
		t.Fatalf("center = %v, want ~%v", an.Metrics.CenterOffsetHz, toneHz)
	}
	if an.Metrics.SnrDB < 30 {
		t.Fatalf("SNR = %v dB, want > 30", an.Metrics.SnrDB)
	}
	if an.Metrics.PowerDB < -10 || an.Metrics.PowerDB > 10 {
		t.Fatalf("power = %v dBFS, want around 0", an.Metrics.PowerDB)
	}
}

func TestHackrfHelpers(t *testing.T) {
	if got := nearestHackrfBw(2e6); got != 1.75e6 {
		t.Fatalf("nearestHackrfBw(2e6) = %v, want 1.75e6", got)
	}
	if got := nearestHackrfBw(20e6); got != 20e6 {
		t.Fatalf("nearestHackrfBw(20e6) = %v, want 20e6", got)
	}
	if d, err := parseDevice("HackRF"); err != nil || d != deviceHackrf {
		t.Fatalf("parseDevice(HackRF) = %q, %v", d, err)
	}
	if _, err := parseDevice("unknown"); err == nil {
		t.Fatal("parseDevice(unknown) should fail")
	}
}

func TestNormalizeURI(t *testing.T) {
	cases := map[string]string{
		"192.168.2.1":     "ip:192.168.2.1",
		"  192.168.1.10 ": "ip:192.168.1.10",
		"ip:192.168.1.10": "ip:192.168.1.10",
		"usb:":            "usb:",
		"":                "",
	}
	for in, want := range cases {
		if got := normalizeURI(in); got != want {
			t.Fatalf("normalizeURI(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestShapeSaveLoadAndCompare(t *testing.T) {
	w3a, w10a := 5e6, 5.75e6
	w3b, w10b := 5e6, 6.25e6
	makeShape := func(w3, w10 float64, level, power, snr float64) Shape {
		n := 256
		f := make([]float64, n)
		db := make([]float64, n)
		for i := range n {
			x := -4e6 + 8e6*float64(i)/float64(n-1)
			f[i] = x
			db[i] = -math.Pow(math.Abs(x)/3e6, 4)
		}
		return Shape{
			Format: shapeFormat, CreatedUnix: int64(level * 100), CenterHz: 950e6,
			SampleRateHz: 20e6, TrackBwHz: 8e6, FftSize: fftSize,
			LevelDB: level, PowerDB: power, NoiseDB: level - snr, SnrDB: snr,
			Width3Hz: &w3, Width10Hz: &w10, FreqOffsetHz: f, SpectrumDB: db,
		}
	}
	a := makeShape(w3a, w10a, -50, -10, 20)
	b := makeShape(w3b, w10b, -49, -9, 22)
	dir := t.TempDir()
	pa := filepath.Join(dir, "a.json")
	pb := filepath.Join(dir, "b.json")
	if err := SaveShape(pa, a); err != nil {
		t.Fatal(err)
	}
	if err := SaveShape(pb, b); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(pa); err != nil {
		t.Fatal(err)
	}
	la, err := LoadShape(pa)
	if err != nil {
		t.Fatal(err)
	}
	lb, err := LoadShape(pb)
	if err != nil {
		t.Fatal(err)
	}
	cmp := CompareShapes(la, lb)
	if math.Abs(cmp.DeltaLevel-1) > 1e-9 || math.Abs(cmp.DeltaPower-1) > 1e-9 || math.Abs(cmp.DeltaSNR-2) > 1e-9 {
		t.Fatalf("unexpected deltas: %+v", cmp)
	}
	if cmp.DeltaR == nil || *cmp.DeltaR <= 0 {
		t.Fatalf("expected positive rolloff delta, got %v", cmp.DeltaR)
	}
	if math.IsNaN(cmp.ShapeRMS) {
		t.Fatal("shape RMS should be finite")
	}
	listed := ListShapes(dir)
	if len(listed) != 2 {
		t.Fatalf("ListShapes = %d, want 2", len(listed))
	}
}
