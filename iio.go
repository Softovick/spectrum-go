package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	iioBlockBytes    = blockSamples * 4
	hackrfBlockBytes = blockSamples * 2
)

var hackrfFilterBws = []float64{
	1.75e6, 2.5e6, 3.5e6, 5e6, 5.5e6, 6e6, 7e6, 8e6,
	9e6, 10e6, 12e6, 14e6, 15e6, 20e6, 24e6, 28e6,
}

type RadioConfig struct {
	Device   string
	URI      string
	CenterHz float64
	RateHz   float64
	BwHz     float64
	GainDB   *float64
	LNADB    float64
	VGADB    float64
	Amp      bool
	ToolsDir string
}

func (c RadioConfig) sampleFormat() SampleFormat {
	if c.Device == deviceHackrf {
		return SampleCS8
	}
	return SampleSC16
}

func parseDevice(s string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", deviceAntsdr:
		return deviceAntsdr, nil
	case deviceHackrf:
		return deviceHackrf, nil
	default:
		return "", fmt.Errorf("unknown device %q (use antsdr or hackrf)", s)
	}
}

func nearestHackrfBw(hz float64) float64 {
	if hz <= 0 {
		hz = 20e6
	}
	best := hackrfFilterBws[0]
	bestDiff := hz - best
	if bestDiff < 0 {
		bestDiff = -bestDiff
	}
	for _, v := range hackrfFilterBws[1:] {
		d := hz - v
		if d < 0 {
			d = -d
		}
		if d < bestDiff {
			best, bestDiff = v, d
		}
	}
	return best
}

func detectHackrf(toolsDir string) bool {
	tool, err := resolveTool("hackrf_info", toolsDir)
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	return exec.CommandContext(ctx, tool).Run() == nil
}

func resolveTool(name, toolsDir string) (string, error) {
	candidates := []string{name}
	if runtime.GOOS == "windows" && !strings.HasSuffix(strings.ToLower(name), ".exe") {
		candidates = []string{name + ".exe", name}
	}
	if toolsDir != "" {
		for _, c := range candidates {
			p := filepath.Join(toolsDir, c)
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p, nil
			}
		}
		return "", fmt.Errorf("%s not found in --tools-dir %q", name, toolsDir)
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		for _, c := range candidates {
			p := filepath.Join(dir, c)
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p, nil
			}
		}
	}
	for _, c := range candidates {
		if p, err := exec.LookPath(c); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("%s not found in PATH (install required tools or pass --tools-dir)", name)
}

func runTool(ctx context.Context, tool string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, tool, args...)
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = strings.TrimSpace(out.String())
		}
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("%s: %s", filepath.Base(tool), msg)
	}
	return strings.TrimSpace(out.String()), nil
}

func validateHackrfConfig(c RadioConfig) error {
	if c.RateHz < 2e6 || c.RateHz > 20e6 {
		return fmt.Errorf("HackRF sample rate %.3f MHz out of range 2..20 MHz", c.RateHz/1e6)
	}
	if c.CenterHz < 1e6 || c.CenterHz > 6000e6 {
		return fmt.Errorf("HackRF frequency %.3f MHz out of supported range 1..6000 MHz", c.CenterHz/1e6)
	}
	if c.LNADB < 0 || c.LNADB > 40 {
		return fmt.Errorf("HackRF LNA gain %.1f dB out of range 0..40", c.LNADB)
	}
	if c.VGADB < 0 || c.VGADB > 62 {
		return fmt.Errorf("HackRF VGA gain %.1f dB out of range 0..62", c.VGADB)
	}
	_, err := resolveTool("hackrf_transfer", c.ToolsDir)
	return err
}

func applyDeviceConfig(c RadioConfig) error {
	if c.Device == deviceHackrf {
		return validateHackrfConfig(c)
	}
	iioAttr, err := resolveTool("iio_attr", c.ToolsDir)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	steps := [][]string{
		{"-u", c.URI, "-o", "-c", "ad9361-phy", "altvoltage0", "frequency", fmt.Sprintf("%d", int64(c.CenterHz+0.5))},
		{"-u", c.URI, "-i", "-c", "ad9361-phy", "voltage0", "sampling_frequency", fmt.Sprintf("%d", int64(c.RateHz+0.5))},
		{"-u", c.URI, "-c", "cf-ad9361-lpc", "voltage0", "sampling_frequency", fmt.Sprintf("%d", int64(c.RateHz+0.5))},
		{"-u", c.URI, "-i", "-c", "ad9361-phy", "voltage0", "rf_bandwidth", fmt.Sprintf("%d", int64(c.BwHz+0.5))},
	}
	if c.GainDB != nil {
		steps = append(steps,
			[]string{"-u", c.URI, "-i", "-c", "ad9361-phy", "voltage0", "gain_control_mode", "manual"},
			[]string{"-u", c.URI, "-i", "-c", "ad9361-phy", "voltage0", "hardwaregain", fmt.Sprintf("%.1f", *c.GainDB)},
		)
	}
	for _, args := range steps {
		if _, err := runTool(ctx, iioAttr, args...); err != nil {
			return err
		}
	}
	return nil
}

func setFrequency(c RadioConfig, hz float64) error {
	if c.Device == deviceHackrf {
		return fmt.Errorf("HackRF retunes by restarting the stream")
	}
	iioAttr, err := resolveTool("iio_attr", c.ToolsDir)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err = runTool(ctx, iioAttr, "-u", c.URI, "-o", "-c", "ad9361-phy",
		"altvoltage0", "frequency", fmt.Sprintf("%d", int64(hz+0.5)))
	return err
}

func setGain(c RadioConfig) error {
	if c.Device == deviceHackrf {
		return fmt.Errorf("HackRF gain applies by restarting the stream")
	}
	iioAttr, err := resolveTool("iio_attr", c.ToolsDir)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	mode := "slow_attack"
	if c.GainDB != nil {
		mode = "manual"
	}
	if _, err := runTool(ctx, iioAttr, "-u", c.URI, "-i", "-c", "ad9361-phy",
		"voltage0", "gain_control_mode", mode); err != nil {
		return err
	}
	if c.GainDB != nil {
		_, err = runTool(ctx, iioAttr, "-u", c.URI, "-i", "-c", "ad9361-phy",
			"voltage0", "hardwaregain", fmt.Sprintf("%.1f", *c.GainDB))
	}
	return err
}

type SharedBlock struct {
	mu   sync.Mutex
	data []byte
	seq  uint64
	err  string
}

func (s *SharedBlock) Snapshot(lastSeq uint64, dst []byte) ([]byte, uint64, string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seq == lastSeq && s.err == "" {
		return dst, lastSeq, s.err, false
	}
	if len(dst) != len(s.data) {
		dst = make([]byte, len(s.data))
	}
	copy(dst, s.data)
	return dst, s.seq, s.err, s.seq != lastSeq
}

func (s *SharedBlock) Error() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

type Stream struct {
	cmd    *exec.Cmd
	shared *SharedBlock
	done   chan struct{}
}

func startProcessStream(tool string, args []string, blockBytes int) (*Stream, error) {
	cmd := exec.Command(tool, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start %s: %w", filepath.Base(tool), err)
	}
	shared := &SharedBlock{data: make([]byte, blockBytes)}
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, blockBytes)
		for {
			if _, err := io.ReadFull(stdout, buf); err != nil {
				_ = cmd.Wait()
				msg := strings.TrimSpace(stderr.String())
				if msg == "" {
					msg = err.Error()
				}
				shared.mu.Lock()
				shared.err = "IQ stream stopped / поток остановлен: " + msg
				shared.mu.Unlock()
				return
			}
			shared.mu.Lock()
			copy(shared.data, buf)
			shared.seq++
			shared.mu.Unlock()
		}
	}()
	return &Stream{cmd: cmd, shared: shared, done: done}, nil
}

func startIioStream(c RadioConfig) (*Stream, error) {
	iioReaddev, err := resolveTool("iio_readdev", c.ToolsDir)
	if err != nil {
		return nil, err
	}
	args := []string{"-u", c.URI, "-b", "65536", "-s", "0",
		"cf-ad9361-lpc", "voltage0", "voltage1"}
	return startProcessStream(iioReaddev, args, iioBlockBytes)
}

func startHackrfStream(c RadioConfig) (*Stream, error) {
	if err := validateHackrfConfig(c); err != nil {
		return nil, err
	}
	hackrfTransfer, err := resolveTool("hackrf_transfer", c.ToolsDir)
	if err != nil {
		return nil, err
	}
	amp := "0"
	if c.Amp {
		amp = "1"
	}
	args := []string{
		"-r", "-",
		"-f", fmt.Sprintf("%.0f", c.CenterHz),
		"-s", fmt.Sprintf("%.0f", c.RateHz),
		"-l", fmt.Sprintf("%.0f", c.LNADB),
		"-g", fmt.Sprintf("%.0f", c.VGADB),
		"-a", amp,
		"-b", fmt.Sprintf("%.0f", nearestHackrfBw(c.BwHz)),
	}
	var lastErr error
	for range 3 {
		stream, err := startProcessStream(hackrfTransfer, args, hackrfBlockBytes)
		if err != nil {
			return nil, err
		}
		time.Sleep(500 * time.Millisecond)
		if msg := stream.shared.Error(); msg != "" {
			stream.Stop()
			lastErr = fmt.Errorf("%s", msg)
			time.Sleep(200 * time.Millisecond)
			continue
		}
		return stream, nil
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("hackrf_transfer failed to start")
}

func startStream(c RadioConfig) (*Stream, error) {
	if c.Device == deviceHackrf {
		return startHackrfStream(c)
	}
	return startIioStream(c)
}

func (s *Stream) Stop() {
	if s == nil || s.cmd == nil || s.cmd.Process == nil {
		return
	}
	if runtime.GOOS == "windows" {
		_ = s.cmd.Process.Kill()
	} else {
		// hackrf_transfer closes USB cleanly on SIGINT; SIGKILL can leave the device
		// busy for the next start.
		_ = s.cmd.Process.Signal(os.Interrupt)
	}
	if s.done != nil {
		select {
		case <-s.done:
		case <-time.After(800 * time.Millisecond):
			_ = s.cmd.Process.Kill()
			select {
			case <-s.done:
			case <-time.After(300 * time.Millisecond):
			}
		}
	}
}
