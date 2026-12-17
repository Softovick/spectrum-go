package main

import (
	"bufio"
	"flag"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

var version = "0.1.0"

func main() {
	if len(os.Args) > 1 && (os.Args[1] == "--version" || os.Args[1] == "-version" || os.Args[1] == "version") {
		fmt.Printf("spectrum-go %s\n", version)
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "compare" {
		if err := runCompare(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
		return
	}
	if shouldAutoTerminal(os.Args[1:]) && relaunchInTerminal() {
		return
	}
	if err := runLive(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		maybePause()
		os.Exit(1)
	}
}

// On Linux a raw binary has no terminal when double-clicked in a file manager.
// Detect that case and reopen ourselves inside a terminal emulator.
func isTerminal() bool {
	if runtime.GOOS == "windows" {
		st, err := os.Stdout.Stat()
		return err == nil && st.Mode()&os.ModeCharDevice != 0
	}
	cmd := exec.Command("sh", "-c", "test -t 0 && test -t 1")
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run() == nil
}

func shouldAutoTerminal(args []string) bool {
	if runtime.GOOS == "windows" || os.Getenv("ANTSDR_TUI_TERMINAL") != "" || isTerminal() {
		return false
	}
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return false
	}
	for _, a := range args {
		if a == "-h" || a == "--help" {
			return false
		}
	}
	return true
}

func relaunchInTerminal() bool {
	self, err := os.Executable()
	if err != nil {
		return false
	}
	type spec struct {
		name string
		args []string
	}
	specs := []spec{
		{"x-terminal-emulator", []string{"-e"}},
		{"konsole", []string{"-e"}},
		{"gnome-terminal", []string{"--"}},
		{"kitty", []string{"--"}},
		{"alacritty", []string{"-e"}},
		{"xfce4-terminal", []string{"-x"}},
		{"xterm", []string{"-e"}},
		{"foot", []string{"--"}},
	}
	for _, sp := range specs {
		if _, err := exec.LookPath(sp.name); err != nil {
			continue
		}
		args := append([]string(nil), sp.args...)
		args = append(args, self)
		args = append(args, os.Args[1:]...)
		cmd := exec.Command(sp.name, args...)
		cmd.Env = append(os.Environ(), "ANTSDR_TUI_TERMINAL=1")
		if err := cmd.Start(); err == nil {
			return true
		}
	}
	return false
}

// Keep the console open on startup errors when launched by double-click.
func maybePause() {
	if os.Getenv("ANTSDR_NO_PAUSE") != "" {
		return
	}
	st, err := os.Stdin.Stat()
	if err != nil || st.Mode()&os.ModeCharDevice == 0 {
		return
	}
	fmt.Fprintln(os.Stderr, "Press Enter to exit...")
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
}

func runLive(args []string) error {
	fs := flag.NewFlagSet("spectrum-go", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	deviceFlag := fs.String("device", deviceAntsdr, "radio backend: antsdr or hackrf")
	hackrf := fs.Bool("hackrf", false, "use HackRF USB backend (same as --device hackrf)")
	uri := fs.String("uri", "ip:192.168.1.10", "libiio URI of ANTSDR, e.g. ip:192.168.1.10 or usb:")
	usb := fs.Bool("usb", false, "use USB RNDIS URI ip:192.168.2.1 (ANTSDR)")
	freq := fs.Float64("freq", 950e6, "initial RX LO frequency, Hz")
	rate := fs.Float64("rate", 20e6, "sample rate, Hz (ANTSDR default 20 MHz; HackRF default 10 MHz, range 2..20 MHz)")
	trackBw := fs.Float64("track-bw", 8e6, "initial tracking bandwidth, Hz")
	bw := fs.Float64("bw", 0, "RX analog/baseband bandwidth, Hz (0 = default)")
	gain := fs.Float64("gain", math.NaN(), "manual RX gain, dB (ANTSDR only)")
	lna := fs.Float64("lna", 0, "HackRF RX LNA gain, dB (0..40, step 8)")
	vga := fs.Float64("vga", 0, "HackRF RX VGA gain, dB (0..62, step 2)")
	amp := fs.Bool("amp", false, "enable HackRF RF amplifier")
	modFlag := fs.String("mod", "qpsk", "constellation modulation: bpsk, qpsk, 8psk, 16apsk, 32apsk or cw")
	modcodFlag := fs.String("modcod", "auto", "optional modcod MOD-RATE (e.g. qpsk-1/4) for constellation view")
	symbolRate := fs.Float64("symbol-rate", 0, "symbol rate Hz for constellation view (0 = auto)")
	refreshMs := fs.Int("refresh-ms", 250, "TUI analysis refresh interval, ms (100..10000)")
	dir := fs.String("dir", ".", "directory for saved shape files and comparison")
	toolsDir := fs.String("tools-dir", "", "directory containing iio_readdev/iio_attr/hackrf_transfer (default: PATH)")
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "Usage: spectrum-go [live] [flags]\n       spectrum-go compare [--dir DIR] [files...]\n       spectrum-go --version\n\n")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q (use 'compare' subcommand to compare files)", fs.Arg(0))
	}
	rateSet := false
	connExplicit := false
	modExplicit := false
	modcodExplicit := false
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "rate":
			rateSet = true
		case "device", "hackrf", "uri", "usb":
			connExplicit = true
		case "mod":
			modExplicit = true
		case "modcod":
			modcodExplicit = true
		}
	})
	modMode, err := normalizeModMode(*modFlag)
	if err != nil {
		return err
	}
	codeRate := ""
	if modcodExplicit && *modcodFlag != "" && !strings.EqualFold(strings.TrimSpace(*modcodFlag), "auto") {
		mcMod, mcRate, err := parseModcod(*modcodFlag)
		if err != nil {
			return err
		}
		if modExplicit && modMode != mcMod {
			return fmt.Errorf("conflicting --mod %s and --modcod %s", modMode, *modcodFlag)
		}
		modMode = mcMod
		codeRate = mcRate
	}
	device, err := parseDevice(*deviceFlag)
	if err != nil {
		return err
	}
	if *hackrf {
		device = deviceHackrf
	}
	if *usb {
		*uri = usbURI
	}
	if !connExplicit && detectHackrf(*toolsDir) {
		device = deviceHackrf
	}
	if device == deviceHackrf && !rateSet {
		*rate = 10e6
	}
	if *rate <= 0 {
		return fmt.Errorf("--rate must be > 0")
	}
	if *freq <= 0 {
		return fmt.Errorf("--freq must be > 0")
	}
	if *symbolRate < 0 || (*symbolRate > 0 && *symbolRate > *rate) {
		return fmt.Errorf("--symbol-rate must be 0 (auto) or in (0, --rate]")
	}
	if *refreshMs < 100 || *refreshMs > 10000 {
		return fmt.Errorf("--refresh-ms must be in 100..10000")
	}
	bwHz := *bw
	if bwHz == 0 {
		bwHz = math.Min(*rate, 40e6)
	}
	if device == deviceHackrf {
		if bwHz > 28e6 {
			bwHz = 28e6
		}
		bwHz = nearestHackrfBw(bwHz)
	} else if bwHz > 56e6 {
		bwHz = 56e6
	}
	tb := *trackBw
	if tb < 500e3 {
		tb = 500e3
	}
	if tb > *rate {
		tb = *rate
	}
	var gainPtr *float64
	if !math.IsNaN(*gain) {
		if device == deviceHackrf {
			return fmt.Errorf("--gain is for ANTSDR; use --lna/--vga/--amp for HackRF")
		}
		g := *gain
		gainPtr = &g
	}
	if device == deviceHackrf {
		*uri = hackrfURI
	}
	cfg := RadioConfig{
		Device: device, URI: *uri, CenterHz: *freq, RateHz: *rate, BwHz: bwHz,
		GainDB: gainPtr, LNADB: *lna, VGADB: *vga, Amp: *amp, ToolsDir: *toolsDir,
	}
	var stream *Stream
	var initErr error
	if err := applyDeviceConfig(cfg); err != nil {
		initErr = err
	} else if s, err := startStream(cfg); err != nil {
		initErr = err
	} else {
		stream = s
	}
	if stream != nil {
		defer stream.Stop()
	}
	m := newModel(cfg, *dir, tb, stream, modMode, codeRate, *symbolRate, *refreshMs)
	m.rateExplicit = rateSet
	if initErr != nil {
		m.showConnectError(initErr)
	}
	p := tea.NewProgram(m, tea.WithAltScreen())
	_, err = p.Run()
	return err
}

func runCompare(args []string) error {
	fs := flag.NewFlagSet("compare", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dir := fs.String("dir", ".", "directory to scan for saved shapes when no files are given")
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "Usage: spectrum-go compare [--dir DIR] [file.json ...]\n\n")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	var entries []ShapeEntry
	if fs.NArg() > 0 {
		for _, p := range fs.Args() {
			s, err := LoadShape(p)
			if err != nil {
				return fmt.Errorf("%s: %w", p, err)
			}
			entries = append(entries, ShapeEntry{Path: p, Shape: s})
		}
	} else {
		entries = ListShapes(*dir)
	}
	if len(entries) == 0 {
		return fmt.Errorf("no saved shape files found in %s", *dir)
	}

	base := entries[0]
	fmt.Printf("baseline: %s\n\n", filepath.Base(base.Path))
	header := fmt.Sprintf("%-28s %9s %9s %7s %8s %8s %8s %8s %7s %8s %8s %7s %7s %8s",
		"file", "Level", "Power", "SNR", "w3 MHz", "w6 MHz", "w10 MHz", "w20 MHz",
		"OBW MHz", "R10", "dLevel", "dPower", "dSNR", "dR/Shape")
	sep := strings.Repeat("-", len(header))
	fmt.Println(header)
	fmt.Println(sep)
	for _, e := range entries {
		cmp := CompareShapes(base.Shape, e.Shape)
		r10 := "n/a"
		if cmp.OtherR != nil {
			r10 = fmt.Sprintf("%.3f", *cmp.OtherR)
		}
		dR := "n/a"
		if cmp.DeltaR != nil {
			dR = fmt.Sprintf("%+.3f", *cmp.DeltaR)
		}
		shapeD := "n/a"
		if !math.IsNaN(cmp.ShapeRMS) {
			shapeD = fmt.Sprintf("%.2f", cmp.ShapeRMS)
		}
		fmt.Printf("%-28s %9.2f %9.2f %7.2f %8s %8s %8s %8s %8s %7s %+8.2f %+7.2f %+7.2f %s / %s\n",
			truncateName(filepath.Base(e.Path), 28),
			e.Shape.LevelDB, e.Shape.PowerDB, e.Shape.SnrDB,
			fmtPtr(e.Shape.Width3Hz, 1e6, 3), fmtPtr(e.Shape.Width6Hz, 1e6, 3),
			fmtPtr(e.Shape.Width10Hz, 1e6, 3), fmtPtr(e.Shape.Width20Hz, 1e6, 3),
			fmtPtr(e.Shape.Obw99Hz, 1e6, 3), r10,
			cmp.DeltaLevel, cmp.DeltaPower, cmp.DeltaSNR, dR, shapeD)
	}
	fmt.Println("\nDelta columns are relative to the baseline; Shape is RMS spectral difference in dB.")
	return nil
}
