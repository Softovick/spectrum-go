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

func TestAnalyzeConstellationAutoDetect(t *testing.T) {
	const fs = 10e6
	const rs = 1.25e6
	const foff = 12e3
	samples := 32768
	for _, order := range []int{2, 4, 8} {
		raw := synthPSK(t, order, fs, rs, samples, foff, 0.015, uint64(100+order))
		c, err := AnalyzeConstellation(raw, fs, SampleSC16, "auto", 0)
		if err != nil {
			t.Fatalf("order %d: %v", order, err)
		}
		if c.Order != order {
			t.Errorf("order %d: detected %d (rel errors %v)", order, c.Order, c.RelErr)
		}
		if c.Auto != true {
			t.Errorf("order %d: expected auto", order)
		}
		if c.Evm > 0.16 {
			t.Errorf("order %d: EVM %.3f too high", order, c.Evm)
		}
		if c.Confidence < 0.35 {
			t.Errorf("order %d: confidence %.2f too low (rel %.3f)", order, c.Confidence, c.RelErr)
		}
		if math.Abs(c.SymbolRateHz-rs)/rs > 0.002 {
			t.Errorf("order %d: symbol rate %.1f want %.1f", order, c.SymbolRateHz, rs)
		}
		if math.Abs(c.OffsetHz-foff) > 1500 {
			t.Errorf("order %d: offset %.1f want %.1f", order, c.OffsetHz, foff)
		}
		if len(c.Counts) != order {
			t.Errorf("order %d: counts %v", order, c.Counts)
		}
		for _, n := range c.Counts {
			if n < 20 {
				t.Errorf("order %d: cluster count %v", order, c.Counts)
			}
		}
	}
}

func TestAnalyzeConstellationManual(t *testing.T) {
	raw := synthPSK(t, 8, 10e6, 1.25e6, 32768, -8e3, 0.01, 777)
	c, err := AnalyzeConstellation(raw, 10e6, SampleSC16, "8psk", 0)
	if err != nil {
		t.Fatal(err)
	}
	if c.Auto || c.Order != 8 {
		t.Fatalf("manual: auto=%v order=%d", c.Auto, c.Order)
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
	c, err := AnalyzeConstellation(raw, fs, SampleSC16, "auto", 0)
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

func TestModcodParsing(t *testing.T) {
	mod, rate, err := parseModcod("qpsk-1/4")
	if err != nil || mod != "qpsk" || rate != "1/4" {
		t.Fatalf("parse qpsk-1/4: %q %q %v", mod, rate, err)
	}
	mod, rate, err = parseModcod("8psk 3/4")
	if err != nil || mod != "8psk" || rate != "3/4" {
		t.Fatalf("parse 8psk 3/4: %q %q %v", mod, rate, err)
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
