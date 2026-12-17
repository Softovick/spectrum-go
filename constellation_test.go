package main

import (
	"encoding/binary"
	"math"
	"math/rand/v2"
	"testing"
)

func synthPSK(t *testing.T, order int, fs, rs float64, samples int, foff, noiseFrac float64, seed uint64) []byte {
	t.Helper()
	initRRC()
	sps := fs / rs
	span := 8
	nsym := samples/int(sps) + 2*span + 8
	rng := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	syms := make([]complex128, nsym)
	step := 2 * math.Pi / float64(order)
	for i := range syms {
		k := rng.IntN(order)
		ph := float64(k) * step
		syms[i] = complex(math.Cos(ph), math.Sin(ph))
	}
	sig := make([]complex128, samples)
	start := float64(span) * sps
	for n := range samples {
		var sum complex128
		for k := range nsym {
			off := float64(n) - (float64(k)*sps - start)
			if math.Abs(off) > float64(span)*sps {
				continue
			}
			h := rrcLookup(math.Abs(off) / sps)
			sum += syms[k] * complex(h, 0)
		}
		sig[n] = sum
	}
	var power float64
	for _, v := range sig {
		power += real(v)*real(v) + imag(v)*imag(v)
	}
	rms := math.Sqrt(power / float64(samples))
	if rms < 1e-12 {
		rms = 1
	}
	scale := 4000 / rms
	noise := noiseFrac * rms
	for n := range sig {
		ph := 2 * math.Pi * foff * float64(n) / fs
		v := sig[n] * complex(math.Cos(ph), math.Sin(ph))
		if noise > 0 {
			v += complex(rng.NormFloat64()*noise, rng.NormFloat64()*noise)
		}
		sig[n] = v
	}
	raw := make([]byte, samples*4)
	for n, v := range sig {
		off := n * 4
		binary.LittleEndian.PutUint16(raw[off:], uint16(int16(math.Round(real(v)*scale))))
		binary.LittleEndian.PutUint16(raw[off+2:], uint16(int16(math.Round(imag(v)*scale))))
	}
	return raw
}

func TestAnalyzeConstellationExplicitPSK(t *testing.T) {
	const fs = 10e6
	const rs = 1.25e6
	const foff = 12e3
	samples := 32768
	for _, tc := range []struct {
		mode  string
		order int
	}{
		{"bpsk", 2}, {"qpsk", 4}, {"8psk", 8},
	} {
		raw := synthPSK(t, tc.order, fs, rs, samples, foff, 0.015, uint64(100+tc.order))
		c, err := AnalyzeConstellation(raw, fs, SampleSC16, tc.mode, 0)
		if err != nil {
			t.Fatalf("order %d: %v", tc.order, err)
		}
		if c.Order != tc.order || c.Modulation != modulationName(tc.order) {
			t.Errorf("order %d: got %d (%s)", tc.order, c.Order, c.Modulation)
		}
		if c.Hint != "" {
			t.Errorf("order %d: unexpected hint %q", tc.order, c.Hint)
		}
		if c.Evm > 0.16 {
			t.Errorf("order %d: EVM %.3f too high", tc.order, c.Evm)
		}
		if c.SnrDB < 15 {
			t.Errorf("order %d: SNR %.2f dB too low", tc.order, c.SnrDB)
		}
		if math.Abs(c.SymbolRateHz-rs)/rs > 0.002 {
			t.Errorf("order %d: symbol rate %.1f want %.1f", tc.order, c.SymbolRateHz, rs)
		}
		if math.Abs(c.OffsetHz-foff) > 1500 {
			t.Errorf("order %d: offset %.1f want %.1f", tc.order, c.OffsetHz, foff)
		}
		if len(c.Counts) != tc.order {
			t.Errorf("order %d: counts %v", tc.order, c.Counts)
		}
		for _, n := range c.Counts {
			if n < 20 {
				t.Errorf("order %d: cluster count %v", tc.order, c.Counts)
			}
		}
	}
}

func TestNoisyQPSKNotMismatchHint(t *testing.T) {
	raw := synthPSK(t, 4, 10e6, 1.25e6, 32768, 12000, 0.8, 42)
	c, err := AnalyzeConstellation(raw, 10e6, SampleSC16, "qpsk", 0)
	if err != nil {
		t.Fatal(err)
	}
	if c.Order != 4 || c.Modulation != "QPSK" {
		t.Fatalf("noisy QPSK reported as %s (order %d, EVM %.3f)", c.Modulation, c.Order, c.Evm)
	}
	if c.Hint != "" {
		t.Fatalf("noisy QPSK false mismatch hint %q", c.Hint)
	}
}

func TestAnalyzeConstellationManual(t *testing.T) {
	raw := synthPSK(t, 8, 10e6, 1.25e6, 32768, -8e3, 0.01, 777)
	c, err := AnalyzeConstellation(raw, 10e6, SampleSC16, "8psk", 0)
	if err != nil {
		t.Fatal(err)
	}
	if c.Order != 8 || c.Hint != "" {
		t.Fatalf("manual: order=%d hint=%q", c.Order, c.Hint)
	}
	if c.Evm > 0.16 {
		t.Fatalf("manual EVM %.3f", c.Evm)
	}
	if !c.RateAuto {
		t.Errorf("expected auto symbol rate")
	}
}

func TestAnalyzeConstellationDirectRawSymbols(t *testing.T) {
	const fs = 10e6
	const n = 4096
	rng := rand.New(rand.NewPCG(9, 9^0x9e3779b97f4a7c15))
	raw := make([]byte, n*4)
	for i := range n {
		ph := 2 * math.Pi * float64(rng.IntN(4)) / 4
		re := 3500 * math.Cos(ph)
		im := 3500 * math.Sin(ph)
		off := i * 4
		binary.LittleEndian.PutUint16(raw[off:], uint16(int16(math.Round(re))))
		binary.LittleEndian.PutUint16(raw[off+2:], uint16(int16(math.Round(im))))
	}
	c, err := AnalyzeConstellation(raw, fs, SampleSC16, "qpsk", 0)
	if err != nil {
		t.Fatal(err)
	}
	if !c.Direct {
		t.Errorf("expected direct fallback")
	}
	if c.Order != 4 || c.Evm > 0.05 {
		t.Errorf("direct: order=%d evm=%.3f", c.Order, c.Evm)
	}
}

func synthAPSK(t *testing.T, name string, fs, rs float64, samples int, foff, noiseFrac float64, seed uint64) []byte {
	t.Helper()
	initRRC()
	var counts []int
	var radii, phis []float64
	switch name {
	case "16apsk":
		counts = []int{4, 12}
		radii = []float64{1, 3.15}
		phis = []float64{math.Pi / 4, math.Pi / 12}
	case "32apsk":
		counts = []int{4, 12, 16}
		radii = []float64{1, 2.84, 5.27}
		phis = []float64{math.Pi / 4, math.Pi / 12, 0}
	default:
		t.Fatalf("unknown apsk %s", name)
	}
	total := 0
	powerSum := 0.0
	for i, cnt := range counts {
		total += cnt
		powerSum += float64(cnt) * radii[i] * radii[i]
	}
	norm := math.Sqrt(powerSum / float64(total))
	var points []complex128
	for i, cnt := range counts {
		for k := range cnt {
			ph := phis[i] + 2*math.Pi*float64(k)/float64(cnt)
			points = append(points, complex(radii[i]*math.Cos(ph), radii[i]*math.Sin(ph))/complex(norm, 0))
		}
	}
	sps := fs / rs
	span := 8
	nsym := samples/int(sps) + 2*span + 8
	rng := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	syms := make([]complex128, nsym)
	for i := range syms {
		syms[i] = points[rng.IntN(len(points))]
	}
	sig := make([]complex128, samples)
	start := float64(span) * sps
	for n := range samples {
		var sum complex128
		for k := range nsym {
			off := float64(n) - (float64(k)*sps - start)
			if math.Abs(off) > float64(span)*sps {
				continue
			}
			sum += syms[k] * complex(rrcLookup(math.Abs(off)/sps), 0)
		}
		sig[n] = sum
	}
	var power float64
	for _, v := range sig {
		power += real(v)*real(v) + imag(v)*imag(v)
	}
	rms := math.Sqrt(power / float64(samples))
	if rms < 1e-12 {
		rms = 1
	}
	scale := 4000 / rms
	noise := noiseFrac * rms
	for n := range sig {
		ph := 2 * math.Pi * foff * float64(n) / fs
		v := sig[n] * complex(math.Cos(ph), math.Sin(ph))
		if noise > 0 {
			v += complex(rng.NormFloat64()*noise, rng.NormFloat64()*noise)
		}
		sig[n] = v
	}
	raw := make([]byte, samples*4)
	for n, v := range sig {
		off := n * 4
		binary.LittleEndian.PutUint16(raw[off:], uint16(int16(math.Round(real(v)*scale))))
		binary.LittleEndian.PutUint16(raw[off+2:], uint16(int16(math.Round(imag(v)*scale))))
	}
	return raw
}

func synthCW(fs, freq, noiseFrac float64, samples int) []byte {
	raw := make([]byte, samples*4)
	for n := range samples {
		ph := 2 * math.Pi * freq * float64(n) / fs
		re := 3000 * math.Cos(ph)
		im := 3000 * math.Sin(ph)
		if noiseFrac > 0 {
			re += 3000 * noiseFrac * (math.Sin(float64(n)*0.7) + math.Sin(float64(n)*1.9))
			im += 3000 * noiseFrac * (math.Cos(float64(n)*0.4) + math.Cos(float64(n)*2.1))
		}
		off := n * 4
		binary.LittleEndian.PutUint16(raw[off:], uint16(int16(math.Round(re))))
		binary.LittleEndian.PutUint16(raw[off+2:], uint16(int16(math.Round(im))))
	}
	return raw
}

func TestAnalyzeExplicitAPSKAndCW(t *testing.T) {
	const fs = 10e6
	const rs = 3000000
	for _, tc := range []struct {
		name  string
		order int
	}{
		{"16apsk", 16},
		{"32apsk", 32},
	} {
		raw := synthAPSK(t, tc.name, fs, rs, 131072, 800, 0.02, uint64(tc.order))
		c, err := AnalyzeConstellation(raw, fs, SampleSC16, tc.name, 0)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if c.Order != tc.order || c.Modulation != modulationName(tc.order) {
			t.Fatalf("%s: detected order %d mod %s", tc.name, c.Order, c.Modulation)
		}
		if c.Hint != "" {
			t.Fatalf("%s: unexpected hint %q", tc.name, c.Hint)
		}
		if c.Evm > 0.15 || c.Quality < 0.55 {
			t.Fatalf("%s: EVM %.3f quality %.3f", tc.name, c.Evm, c.Quality)
		}
		for _, n := range c.Counts {
			if n == 0 {
				t.Fatalf("%s: empty point bin %v", tc.name, c.Counts)
			}
		}
	}
	raw := synthCW(fs, 2300, 0.08, 65536)
	c, err := AnalyzeConstellation(raw, fs, SampleSC16, "cw", 0)
	if err != nil {
		t.Fatal(err)
	}
	if c.Order != 1 || c.Modulation != "CW" || c.Quality < 0.45 {
		t.Fatalf("CW: order=%d mod=%s quality=%.3f", c.Order, c.Modulation, c.Quality)
	}
	if math.Abs(c.OffsetHz-2300) > 1000 {
		t.Fatalf("CW offset %.1f", c.OffsetHz)
	}
	if _, err := normalizeModMode("16apsk"); err != nil {
		t.Fatalf("16apsk not accepted: %v", err)
	}
	if _, err := normalizeModMode("32apsk"); err != nil {
		t.Fatalf("32apsk not accepted: %v", err)
	}
	if _, err := normalizeModMode("cw"); err != nil {
		t.Fatalf("cw not accepted: %v", err)
	}
	if _, err := normalizeModMode("auto"); err == nil {
		t.Fatalf("auto mode should be rejected")
	}
}

func TestMismatchHintAndSnr(t *testing.T) {
	const fs = 10e6
	const rs = 1.25e6
	raw8 := synthPSK(t, 8, fs, rs, 32768, 12e3, 0.015, 808)
	good, err := AnalyzeConstellation(raw8, fs, SampleSC16, "8psk", 0)
	if err != nil {
		t.Fatal(err)
	}
	wrong, err := AnalyzeConstellation(raw8, fs, SampleSC16, "qpsk", 0)
	if err != nil {
		t.Fatal(err)
	}
	if wrong.Hint != "8PSK" {
		t.Errorf("8PSK seen as QPSK: hint %q, want 8PSK", wrong.Hint)
	}
	if wrong.Quality >= 0.6 {
		t.Errorf("mismatch quality %.3f not lowered", wrong.Quality)
	}
	if good.Hint != "" || good.Quality <= wrong.Quality {
		t.Errorf("selected 8PSK: hint %q quality %.3f vs wrong %.3f", good.Hint, good.Quality, wrong.Quality)
	}
	if good.SnrDB < 15 || wrong.SnrDB <= 0 {
		t.Errorf("SNR: good %.2f wrong %.2f", good.SnrDB, wrong.SnrDB)
	}

	raw4 := synthPSK(t, 4, fs, rs, 32768, 12e3, 0.01, 404)
	for _, mode := range []string{"8psk", "16apsk", "32apsk"} {
		c, err := AnalyzeConstellation(raw4, fs, SampleSC16, mode, 0)
		if err != nil {
			t.Fatalf("%s: %v", mode, err)
		}
		if c.Hint != "QPSK" {
			t.Errorf("QPSK seen as %s: hint %q, want QPSK", mode, c.Hint)
		}
		if c.Quality >= 0.5 {
			t.Errorf("QPSK as %s: quality %.3f not lowered", mode, c.Quality)
		}
	}

	raw16 := synthAPSK(t, "16apsk", fs, 3e6, 131072, 800, 0.02, 1616)
	for _, tc := range []struct {
		mode string
		want string
	}{
		{"8psk", "16APSK"}, {"qpsk", "16APSK"},
	} {
		c, err := AnalyzeConstellation(raw16, fs, SampleSC16, tc.mode, 0)
		if err != nil {
			t.Fatalf("%s: %v", tc.mode, err)
		}
		if c.Hint != tc.want {
			t.Errorf("16APSK seen as %s: hint %q, want %s", tc.mode, c.Hint, tc.want)
		}
	}
}

func TestModcodParsing(t *testing.T) {
	mod, rate, err := parseModcod("qpsk-1/4")
	if err != nil || mod != "qpsk" || rate != "1/4" {
		t.Fatalf("parse qpsk-1/4: %q %q %v", mod, rate, err)
	}
	mod, rate, err = parseModcod("8psk 3/4")
	if err != nil || mod != "8psk" || rate != "3/4" {
		t.Fatalf("parse 8psk 3/4: %q %q %v", mod, rate, err)
	}
	mod, rate, err = parseModcod("auto")
	if err != nil || mod != "" || rate != "" {
		t.Fatalf("parse auto: %q %q %v", mod, rate, err)
	}
	if _, _, err := parseModcod("bad"); err == nil {
		t.Errorf("expected invalid modcod error")
	}
	if _, err := normalizeModMode("16psk"); err == nil {
		t.Errorf("expected invalid modulation error")
	}
}

func TestRenderConstellation(t *testing.T) {
	c := &Constellation{
		Order:  4,
		Points: []complex128{complex(1, 0), complex(-1, 0), complex(0, 1), complex(0, -1)},
	}
	lines := renderConstellation(c, 40, 8)
	if len(lines) < 5 {
		t.Fatalf("short render: %d lines", len(lines))
	}
	for _, l := range lines {
		if l == "" {
			t.Errorf("empty line")
		}
	}
}
