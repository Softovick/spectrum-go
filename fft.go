package main

import "math"

// FFTPlan holds precomputed bit-reversal and twiddle tables for a radix-2 FFT.
type FFTPlan struct {
	N   int
	rev []int
	cos []float64
	sin []float64
}

func NewFFTPlan(n int) *FFTPlan {
	if n < 2 || n&(n-1) != 0 {
		panic("FFT size must be a power of two")
	}
	p := &FFTPlan{N: n, rev: make([]int, n), cos: make([]float64, n/2), sin: make([]float64, n/2)}
	bits := 0
	for v := n; v > 1; v >>= 1 {
		bits++
	}
	for i := 1; i < n; i++ {
		p.rev[i] = p.rev[i>>1]>>1 | (i&1)<<(bits-1)
	}
	for i := range n / 2 {
		a := -2 * math.Pi * float64(i) / float64(n)
		p.cos[i] = math.Cos(a)
		p.sin[i] = math.Sin(a)
	}
	return p
}

// FFT performs an in-place forward DFT. re and im must have length N.
func (p *FFTPlan) FFT(re, im []float64) {
	n := p.N
	for i, j := range p.rev {
		if i < j {
			re[i], re[j] = re[j], re[i]
			im[i], im[j] = im[j], im[i]
		}
	}
	for length := 2; length <= n; length <<= 1 {
		half := length >> 1
		step := n / length
		for start := 0; start < n; start += length {
			for j := range half {
				k := j * step
				wr := p.cos[k]
				wi := p.sin[k]
				a := start + j
				b := a + half
				tr := re[b]*wr - im[b]*wi
				ti := re[b]*wi + im[b]*wr
				re[b] = re[a] - tr
				im[b] = im[a] - ti
				re[a] += tr
				im[a] += ti
			}
		}
	}
}
