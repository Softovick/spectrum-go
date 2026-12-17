package main

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type viewMode int

const (
	modeLive viewMode = iota
	modeCompare
	modeConstellation
)

type tickMsg time.Time

type ConnItem struct {
	Label    string
	Device   string
	URI      string
	Detected bool
	Manual   bool
}

type model struct {
	device       string
	uri          string
	toolsDir     string
	dir          string
	centerHz     float64
	stepHz       float64
	rateHz       float64
	rateExplicit bool
	bwHz         float64
	trackBwHz    float64
	gainDB       *float64
	lnaDB        float64
	vgaDB        float64
	amp          bool
	modMode      string
	codeRate     string
	symbolRateHz float64
	symInput     string
	refreshMS    int

	stream    *Stream
	analyzer  *Analyzer
	rawBuf    []byte
	lastSeq   uint64
	an        *Analysis
	cons      *Constellation
	streamErr string

	status    string
	statusErr bool

	mode          viewMode
	showLegend    bool
	editingConn   bool
	selectingCons bool
	editingGain   bool
	editingSym    bool
	gainSel       int
	origGainDB    *float64
	origLNA       float64
	origVGA       float64
	origAmp       bool
	consMenuRate  bool
	consMenuSel   int
	connManual    bool
	connItems     []ConnItem
	connSel       int
	uriInput      string
	shapes        []ShapeEntry
	sel           int
	base          int

	width, height int
}

func newModel(cfg RadioConfig, dir string, trackBwHz float64, stream *Stream, modMode, codeRate string, symbolRateHz float64, refreshMS int) *model {
	return &model{
		device:       cfg.Device,
		uri:          cfg.URI,
		toolsDir:     cfg.ToolsDir,
		dir:          dir,
		centerHz:     cfg.CenterHz,
		stepHz:       1e6,
		rateHz:       cfg.RateHz,
		bwHz:         cfg.BwHz,
		trackBwHz:    trackBwHz,
		gainDB:       cfg.GainDB,
		lnaDB:        cfg.LNADB,
		vgaDB:        cfg.VGADB,
		amp:          cfg.Amp,
		modMode:      modMode,
		codeRate:     codeRate,
		symbolRateHz: symbolRateHz,
		refreshMS:    refreshMS,
		stream:       stream,
		analyzer:     NewAnalyzer(fftSize),
		status:       "starting... / запуск...",
	}
}

func (m *model) refreshInterval() time.Duration {
	ms := m.refreshMS
	if ms < 100 {
		ms = 100
	}
	if ms > 10000 {
		ms = 10000
	}
	return time.Duration(ms) * time.Millisecond
}

func (m *model) adjustRefresh(delta int) {
	m.refreshMS += delta
	if m.refreshMS < 100 {
		m.refreshMS = 100
	}
	if m.refreshMS > 10000 {
		m.refreshMS = 10000
	}
	m.setStatus(fmt.Sprintf("poll/опрос: %d ms", m.refreshMS), false)
}

func tickCmd(d time.Duration) tea.Cmd {
	return tea.Tick(d, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func (m *model) Init() tea.Cmd {
	return tickCmd(m.refreshInterval())
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil
	case tickMsg:
		m.tick()
		return m, tickCmd(m.refreshInterval())
	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m *model) tick() {
	if m.stream == nil || m.stream.shared == nil {
		return
	}
	raw, seq, errMsg, changed := m.stream.shared.Snapshot(m.lastSeq, m.rawBuf)
	m.rawBuf = raw
	if errMsg != "" {
		m.streamErr = errMsg
		m.setStatus(errMsg, true)
	}
	if m.mode == modeCompare {
		m.lastSeq = seq
		return
	}
	if !changed {
		return
	}
	m.lastSeq = seq
	if m.mode == modeConstellation {
		cons, err := AnalyzeConstellation(m.rawBuf, m.rateHz, m.sampleFormat(), m.modMode, m.symbolRateHz)
		if err != nil {
			m.cons = nil
			m.status = err.Error()
			m.statusErr = true
			return
		}
		m.cons = cons
		if strings.HasPrefix(m.status, "starting") {
			m.status = "constellation / созвездие"
			m.statusErr = false
		}
		if m.streamErr != "" {
			m.status = m.streamErr
			m.statusErr = true
		}
		return
	}
	an, err := m.analyzer.AnalyzeRaw(m.rawBuf, m.rateHz, m.trackBwHz, m.sampleFormat())
	if err != nil {
		m.status = err.Error()
		m.statusErr = true
		return
	}
	m.an = an
	if strings.HasPrefix(m.status, "starting") {
		m.status = "live / поток"
		m.statusErr = false
	}
	if m.streamErr != "" {
		m.status = m.streamErr
		m.statusErr = true
	}
}

func (m *model) setStatus(s string, isErr bool) {
	m.status = s
	m.statusErr = isErr
}

func (m *model) showConnectError(err error) {
	msg := "connect failed / ошибка подключения: " + err.Error()
	m.setStatus(msg, true)
	m.streamErr = msg
	m.openConnectDialog()
	if len(m.connItems) > 0 && m.connItems[0].Detected {
		m.connSel = 0
	}
}

func (m *model) openConnectDialog() {
	m.editingConn = true
	m.connManual = false
	m.loadConnections(false)
}

func (m *model) loadConnections(keep bool) {
	var prev ConnItem
	hasPrev := keep && m.connSel >= 0 && m.connSel < len(m.connItems)
	if hasPrev {
		prev = m.connItems[m.connSel]
	}
	hf := detectHackrf(m.toolsDir)
	items := []ConnItem{
		{Label: "HackRF One USB (hackrf)", Device: deviceHackrf, URI: hackrfURI, Detected: hf},
		{Label: "ANTSDR E310 Ethernet (ip:192.168.1.10)", Device: deviceAntsdr, URI: "ip:192.168.1.10"},
		{Label: "ANTSDR E310 USB RNDIS (ip:192.168.2.1)", Device: deviceAntsdr, URI: usbURI},
	}
	known := m.uri == "ip:192.168.1.10" || m.uri == usbURI || m.device == deviceHackrf
	if m.device == deviceAntsdr && m.uri != "" && !known {
		items = append(items, ConnItem{Label: "ANTSDR custom / текущий: " + m.uri, Device: deviceAntsdr, URI: m.uri})
	}
	items = append(items, ConnItem{Label: "Manual IP / URI... (ввести вручную)", Manual: true})
	m.connItems = items
	m.connSel = 0
	if hasPrev {
		for i, it := range items {
			if it.Manual == prev.Manual && it.Device == prev.Device && it.URI == prev.URI {
				m.connSel = i
				return
			}
		}
	}
	for i, it := range items {
		if !it.Manual && it.Device == m.device && it.URI == m.uri {
			m.connSel = i
			return
		}
	}
	for i, it := range items {
		if it.Detected {
			m.connSel = i
			return
		}
	}
}

func (m *model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	if key == "ctrl+c" {
		return m, tea.Quit
	}
	if m.editingConn {
		if m.connManual {
			switch key {
			case "esc":
				m.connManual = false
				m.setStatus("select connection / выберите подключение", false)
			case "enter":
				raw := strings.TrimSpace(m.uriInput)
				if raw == "" || strings.ContainsAny(raw, " \t") {
					m.setStatus("invalid URI / некорректный URI", true)
					return m, nil
				}
				m.connectInput(raw)
			case "backspace":
				r := []rune(m.uriInput)
				if len(r) > 0 {
					m.uriInput = string(r[:len(r)-1])
				}
			case "ctrl+u":
				m.uriInput = ""
			default:
				if msg.Type == tea.KeyRunes {
					for _, ch := range msg.Runes {
						if ch > 32 && ch < 127 {
							m.uriInput += string(ch)
						}
					}
				}
			}
			return m, nil
		}
		switch key {
		case "esc":
			m.editingConn = false
			m.setStatus("connection cancelled / подключение отменено", false)
		case "up", "k":
			if m.connSel > 0 {
				m.connSel--
			}
		case "down", "j":
			if m.connSel < len(m.connItems)-1 {
				m.connSel++
			}
		case "enter":
			if len(m.connItems) == 0 {
				m.loadConnections(false)
			}
			if m.connSel >= 0 && m.connSel < len(m.connItems) {
				it := m.connItems[m.connSel]
				if it.Manual {
					m.connManual = true
					m.uriInput = m.uri
					m.setStatus("manual IP / URI (Enter — connect, Esc — back)", false)
				} else {
					m.connectDevice(it.Device, it.URI)
				}
			}
		case "e":
			m.connManual = true
			m.uriInput = m.uri
			m.setStatus("manual IP / URI (Enter — connect, Esc — back)", false)
		case "r":
			m.loadConnections(true)
			m.setStatus("connections rescanned / поиск выполнен", false)
		}
		return m, nil
	}
	if m.editingGain {
		m.handleGainKey(key)
		return m, nil
	}
	if m.editingSym {
		m.handleSymKey(key)
		return m, nil
	}
	if m.selectingCons {
		switch key {
		case "esc":
			m.selectingCons = false
			m.setStatus("selection cancelled / выбор отменён", false)
		case "up", "k":
			if m.consMenuSel > 0 {
				m.consMenuSel--
			}
		case "down", "j":
			if m.consMenuRate {
				if m.consMenuSel < len(codeRateList)-1 {
					m.consMenuSel++
				}
			} else if m.consMenuSel < len(constellationModeList)-1 {
				m.consMenuSel++
			}
		case "enter":
			if m.consMenuRate {
				if m.consMenuSel >= 0 && m.consMenuSel < len(codeRateList) {
					m.codeRate = codeRateList[m.consMenuSel]
				}
			} else if m.consMenuSel >= 0 && m.consMenuSel < len(constellationModeList) {
				m.modMode = constellationModeList[m.consMenuSel]
			}
			m.selectingCons = false
			m.cons = nil
			m.lastSeq = 0
			m.setStatus("constellation settings applied / настройки созвездия применены", false)
		}
		return m, nil
	}
	if key == "q" {
		return m, tea.Quit
	}
	if key == "?" {
		m.showLegend = !m.showLegend
		return m, nil
	}
	if m.showLegend {
		if key == "esc" {
			m.showLegend = false
		}
		return m, nil
	}
	if key == "[" {
		m.adjustRefresh(-100)
		return m, nil
	}
	if key == "]" {
		m.adjustRefresh(100)
		return m, nil
	}
	if key == "g" {
		m.openGainDialog()
		return m, nil
	}
	if key == "n" && m.mode == modeConstellation {
		m.openSymDialog()
		return m, nil
	}
	if key == "p" {
		if m.mode == modeConstellation {
			m.mode = modeLive
			m.setStatus("live view / спектр", false)
		} else {
			m.mode = modeConstellation
			m.lastSeq = 0
			m.setStatus("constellation view / созвездие", false)
		}
		return m, nil
	}
	if key == "tab" {
		if m.mode == modeLive {
			m.mode = modeCompare
			m.reloadShapes()
			m.setStatus("compare view / сравнение", false)
		} else {
			m.mode = modeLive
			m.setStatus("live view / спектр", false)
		}
		return m, nil
	}
	if m.mode == modeLive {
		m.handleLiveKey(key)
	} else if m.mode == modeConstellation {
		m.handleConstellationKey(key)
	} else {
		m.handleCompareKey(key)
	}
	return m, nil
}

func (m *model) handleConstellationKey(key string) {
	switch key {
	case "1":
		m.stepHz = 1e3
		m.setStatus("tuning step / шаг: 1 kHz", false)
	case "2":
		m.stepHz = 1e6
		m.setStatus("tuning step / шаг: 1 MHz", false)
	case "3":
		m.stepHz = 10e6
		m.setStatus("tuning step / шаг: 10 MHz", false)
	case "left", "h":
		m.tune(-m.stepHz)
	case "right", "l":
		m.tune(m.stepHz)
	case "up":
		m.cycleStep(1)
	case "down":
		m.cycleStep(-1)
	case "-", "_":
		m.changeTrack(-1e6)
	case "+", "=":
		m.changeTrack(1e6)
	case "m":
		m.selectingCons = true
		m.consMenuRate = false
		m.consMenuSel = 0
		for i, v := range constellationModeList {
			if v == m.modMode {
				m.consMenuSel = i
			}
		}
		m.setStatus("select modulation / выберите модуляцию", false)
	case "k":
		m.selectingCons = true
		m.consMenuRate = true
		m.consMenuSel = 0
		for i, v := range codeRateList {
			if v == m.codeRate {
				m.consMenuSel = i
			}
		}
		m.setStatus("select FEC code rate / выберите код-рейт", false)
	case "c":
		m.openConnectDialog()
		m.setStatus("select connection / выберите подключение", false)
	case "u":
		_ = m.connectInput(usbURI)
	}
}

func (m *model) handleLiveKey(key string) {
	switch key {
	case "1":
		m.stepHz = 1e3
		m.setStatus("tuning step / шаг: 1 kHz", false)
	case "2":
		m.stepHz = 1e6
		m.setStatus("tuning step / шаг: 1 MHz", false)
	case "3":
		m.stepHz = 10e6
		m.setStatus("tuning step / шаг: 10 MHz", false)
	case "left", "h":
		m.tune(-m.stepHz)
	case "right", "l":
		m.tune(m.stepHz)
	case "up":
		m.cycleStep(1)
	case "down":
		m.cycleStep(-1)
	case "-", "_":
		m.changeTrack(-1e6)
	case "+", "=":
		m.changeTrack(1e6)
	case "s":
		m.saveCurrent()
	case "c":
		m.openConnectDialog()
		m.setStatus("select connection / выберите подключение", false)
	case "u":
		_ = m.connectInput(usbURI)
	}
}

func (m *model) config() RadioConfig {
	return RadioConfig{
		Device: m.device, URI: m.uri, CenterHz: m.centerHz, RateHz: m.rateHz,
		BwHz: m.bwHz, GainDB: m.gainDB, LNADB: m.lnaDB, VGADB: m.vgaDB,
		Amp: m.amp, ToolsDir: m.toolsDir,
	}
}

func (m *model) sampleFormat() SampleFormat {
	if m.device == deviceHackrf {
		return SampleCS8
	}
	return SampleSC16
}

func (m *model) cycleStep(dir int) {
	steps := []float64{1e3, 1e6, 10e6}
	idx := 0
	for i, s := range steps {
		if math.Abs(s-m.stepHz) < 1 {
			idx = i
		}
	}
	idx = (idx + dir + len(steps)) % len(steps)
	m.stepHz = steps[idx]
	m.setStatus(fmt.Sprintf("tuning step / шаг: %s", humanFreq(m.stepHz)), false)
}

func (m *model) tune(delta float64) {
	newHz := m.centerHz + delta
	if newHz <= 0 {
		m.setStatus("frequency must be positive / частота должна быть > 0", true)
		return
	}
	if m.stream == nil {
		m.setStatus("not connected / нет подключения — press c", true)
		return
	}
	if m.device == deviceHackrf {
		cfg := m.config()
		cfg.CenterHz = newHz
		if m.stream != nil {
			m.stream.Stop()
			m.stream = nil
		}
		next, err := startStream(cfg)
		if err != nil {
			m.an = nil
			m.cons = nil
			m.lastSeq = 0
			m.setStatus("tune failed / ошибка настройки: "+err.Error(), true)
			return
		}
		m.stream = next
		m.centerHz = newHz
		m.an = nil
		m.cons = nil
		m.lastSeq = 0
		m.streamErr = ""
		m.setStatus(fmt.Sprintf("center / центр: %.6f MHz", newHz/1e6), false)
		return
	}
	if err := setFrequency(m.config(), newHz); err != nil {
		m.setStatus("tune failed / ошибка настройки: "+err.Error(), true)
		return
	}
	m.centerHz = newHz
	m.an = nil
	m.cons = nil
	m.lastSeq = 0
	m.setStatus(fmt.Sprintf("center / центр: %.6f MHz", newHz/1e6), false)
}

func (m *model) changeTrack(delta float64) {
	maxBw := m.rateHz
	if maxBw < 500e3 {
		maxBw = 500e3
	}
	bw := m.trackBwHz + delta
	if bw < 500e3 {
		bw = 500e3
	}
	if bw > maxBw {
		bw = maxBw
	}
	m.trackBwHz = bw
	m.an = nil
	m.cons = nil
	m.lastSeq = 0
	m.setStatus(fmt.Sprintf("tracking BW / полоса: %.3f MHz", bw/1e6), false)
}

func (m *model) saveCurrent() {
	if m.an == nil {
		m.setStatus("no spectrum data to save yet / нет данных спектра", true)
		return
	}
	now := time.Now().Unix()
	shape := m.an.ToShape(m.centerHz, m.rateHz, m.trackBwHz, m.gainDB, m.uri, now)
	base := fmt.Sprintf("shape_%dHz_%d", int64(m.centerHz+0.5), now)
	var path string
	for n := 1; n < 1000; n++ {
		name := base
		if n > 1 {
			name = fmt.Sprintf("%s_%d", base, n)
		}
		path = filepath.Join(m.dir, name+".json")
		if _, err := os.Stat(path); os.IsNotExist(err) {
			break
		}
	}
	if err := SaveShape(path, shape); err != nil {
		m.setStatus("save failed / ошибка сохранения: "+err.Error(), true)
		return
	}
	m.setStatus("saved / сохранено: "+path, false)
}

func (m *model) reloadShapes() {
	m.shapes = ListShapes(m.dir)
	if len(m.shapes) == 0 {
		m.sel, m.base = 0, 0
		m.setStatus("no saved shapes / нет сохранённых форм в "+m.dir, true)
		return
	}
	if m.sel >= len(m.shapes) {
		m.sel = len(m.shapes) - 1
	}
	if m.base >= len(m.shapes) {
		m.base = 0
	}
}

func (m *model) handleCompareKey(key string) {
	if len(m.shapes) == 0 {
		if key == "r" {
			m.reloadShapes()
		}
		return
	}
	switch key {
	case "up", "k":
		if m.sel > 0 {
			m.sel--
		}
	case "down", "j":
		if m.sel < len(m.shapes)-1 {
			m.sel++
		}
	case "enter", "b":
		m.base = m.sel
		m.setStatus("baseline / база: "+filepath.Base(m.shapes[m.base].Path), false)
	case "r":
		m.reloadShapes()
		m.setStatus(fmt.Sprintf("loaded / загружено %d shapes / форм", len(m.shapes)), false)
	}
}

func (m *model) openSymDialog() {
	m.editingSym = true
	m.symInput = ""
	if m.symbolRateHz > 0 {
		m.symInput = fmt.Sprintf("%g", m.symbolRateHz/1e6)
	}
	m.setStatus("symbol rate / символьная скорость", false)
}

func (m *model) handleSymKey(key string) {
	switch key {
	case "esc":
		m.editingSym = false
		m.setStatus("symbol rate cancelled / символьная скорость отменена", false)
	case "backspace":
		r := []rune(m.symInput)
		if len(r) > 0 {
			m.symInput = string(r[:len(r)-1])
		}
	case "ctrl+u":
		m.symInput = ""
	case "enter":
		raw := strings.TrimSpace(m.symInput)
		lower := strings.ToLower(raw)
		if raw == "" || lower == "0" || lower == "auto" {
			m.symbolRateHz = 0
			m.editingSym = false
			m.cons = nil
			m.lastSeq = 0
			m.setStatus("symbol rate: auto / авто", false)
			return
		}
		if strings.HasSuffix(lower, "ms/s") {
			lower = strings.TrimSuffix(lower, "ms/s")
		} else if strings.HasSuffix(lower, "msps") {
			lower = strings.TrimSuffix(lower, "msps")
		} else if strings.HasSuffix(lower, "mhz") {
			lower = strings.TrimSuffix(lower, "mhz")
		}
		val, err := strconv.ParseFloat(lower, 64)
		if err != nil || val <= 0 || math.IsNaN(val) || math.IsInf(val, 0) {
			m.setStatus("invalid symbol rate (MHz, e.g. 3 or 3.0) / некорректная скорость", true)
			return
		}
		hz := val * 1e6
		if hz > m.rateHz {
			m.setStatus("symbol rate must be in (0, sample rate] / скорость не выше частоты выборки", true)
			return
		}
		m.symbolRateHz = hz
		m.editingSym = false
		m.cons = nil
		m.lastSeq = 0
		m.setStatus(fmt.Sprintf("symbol rate: %.6f MS/s / символьная скорость", hz/1e6), false)
	default:
		if len(key) == 1 && key[0] >= 32 && key[0] < 127 {
			m.symInput += key
		}
	}
}

func (m *model) viewSym() string {
	title := "CONSTELLATION / СОЗВЕЗДИЕ — SYMBOL RATE / СИМВОЛЬНАЯ СКОРОСТЬ"
	cur := "auto / авто"
	if m.symbolRateHz > 0 {
		cur = fmt.Sprintf("%.6f MS/s (manual/вручную)", m.symbolRateHz/1e6)
	}
	body := []string{
		styleDim.Render("Current/Сейчас: " + cur),
		styleDim.Render("Sample rate/Частота выборки: " + humanFreq(m.rateHz)),
		"",
		styleAccent.Render("> " + m.symInput),
		"",
		"Enter in MHz, e.g. 3 or 3.0 (3 MS/s); 0 or auto = auto-detect / автоопределение.",
		"Ввод в МГц, напр. 3 или 3.0 (3 МС/с); 0 или auto — автоопределение.",
		"Channel bandwidth/ширина канала — PULSES/ИМПУЛЬСЫ: -/+ TrackBW/полоса (live).",
		"",
		"Enter apply/прим.  Esc cancel/отм.  Backspace del",
	}
	lines := []string{m.frameBox(title, body, m.width)}
	if m.height > 0 && len(lines) > m.height {
		lines = lines[:m.height]
	}
	return strings.Join(lines, "\n")
}

func (m *model) openGainDialog() {
	m.editingGain = true
	m.gainSel = 0
	m.origGainDB = nil
	if m.gainDB != nil {
		v := *m.gainDB
		m.origGainDB = &v
	}
	m.origLNA, m.origVGA, m.origAmp = m.lnaDB, m.vgaDB, m.amp
	m.setStatus("gain settings / настройки усиления", false)
}

func (m *model) restoreGain() {
	m.gainDB, m.lnaDB, m.vgaDB, m.amp = m.origGainDB, m.origLNA, m.origVGA, m.origAmp
}

func (m *model) gainRows() int {
	if m.device == deviceHackrf {
		return 3
	}
	return 1
}

func (m *model) resetGainDefaults() {
	if m.device == deviceHackrf {
		m.lnaDB, m.vgaDB, m.amp = 0, 0, false
	} else {
		m.gainDB = nil
	}
}

func (m *model) adjustGain(dir int) {
	if m.device == deviceHackrf {
		switch m.gainSel {
		case 0:
			m.lnaDB = math.Min(40, math.Max(0, m.lnaDB+float64(dir*8)))
		case 1:
			m.vgaDB = math.Min(62, math.Max(0, m.vgaDB+float64(dir*2)))
		case 2:
			m.amp = !m.amp
		}
		return
	}
	cur := 20.0
	if m.gainDB != nil {
		cur = *m.gainDB
	}
	cur = math.Min(73, math.Max(0, cur+float64(dir)))
	v := cur
	m.gainDB = &v
}

func (m *model) applyGain() {
	if m.device == deviceHackrf {
		if m.stream != nil {
			cfg := m.config()
			m.stream.Stop()
			m.stream = nil
			next, err := startStream(cfg)
			if err != nil {
				m.an, m.cons = nil, nil
				m.editingGain = false
				m.lastSeq = 0
				m.setStatus("gain failed / ошибка усиления: "+err.Error(), true)
				return
			}
			m.stream = next
			m.an, m.cons = nil, nil
			m.lastSeq = 0
			m.streamErr = ""
		}
	} else if err := setGain(m.config()); err != nil {
		m.setStatus("gain failed / ошибка усиления: "+err.Error(), true)
		return
	} else {
		m.an, m.cons = nil, nil
		m.lastSeq = 0
		m.streamErr = ""
	}
	m.editingGain = false
	m.setStatus("gain applied / усиление применено", false)
}

func (m *model) handleGainKey(key string) {
	switch key {
	case "esc":
		m.restoreGain()
		m.editingGain = false
		m.setStatus("gain cancelled / изменение усиления отменено", false)
	case "up", "k":
		if m.gainSel > 0 {
			m.gainSel--
		}
	case "down", "j":
		if m.gainSel < m.gainRows()-1 {
			m.gainSel++
		}
	case "left", "h", "-", "_":
		m.adjustGain(-1)
	case "right", "l", "+", "=":
		m.adjustGain(1)
	case " ":
		if m.device == deviceHackrf && m.gainSel == 2 {
			m.amp = !m.amp
		} else {
			m.adjustGain(1)
		}
	case "a":
		if m.device == deviceAntsdr {
			m.gainDB = nil
		}
	case "d":
		m.resetGainDefaults()
	case "enter":
		m.applyGain()
	}
}

func (m *model) viewGain() string {
	title := "GAIN / УСИЛЕНИЕ — ANTSDR E310"
	device := "ANTSDR E310 (" + m.uri + ")"
	if m.device == deviceHackrf {
		device = "HackRF USB"
	}
	body := []string{styleDim.Render("Device/Устр.: " + device), ""}
	footer := "↑/↓ select/выбор  ←/→ change/изм.  a auto/авто  d defaults/умолч.  Enter apply/прим.  Esc cancel/отм."
	if m.device == deviceHackrf {
		title = "GAIN / УСИЛЕНИЕ — HACKRF ONE"
		amp := "off / выкл"
		if m.amp {
			amp = "on / вкл"
		}
		rows := []string{
			fmt.Sprintf("LNA/МШУ: %.0f dB (0..40, step/шаг 8)", m.lnaDB),
			fmt.Sprintf("VGA/ПЧ: %.0f dB (0..62, step/шаг 2)", m.vgaDB),
			"AMP/УМ: " + amp,
		}
		for i, row := range rows {
			if i == m.gainSel {
				body = append(body, styleAccent.Render("> "+row))
			} else {
				body = append(body, "  "+row)
			}
		}
		body = append(body, "",
			"Applying restarts the HackRF stream / при применении поток HackRF перезапускается.",
			"Defaults are 0 dB to avoid clipping on strong direct input / по умолчанию 0 дБ для сильного входа без клиппинга.",
			"d resets defaults (LNA 0 / VGA 0 / AMP off) / сброс к значениям по умолчанию.")
		footer = "↑/↓ select/выбор  ←/→ change/изм.  d defaults/умолч.  Enter apply/прим.  Esc cancel/отм."
	} else {
		val := "auto / авто (default/по умолчанию)"
		if m.gainDB != nil {
			val = fmt.Sprintf("%.1f dB (manual/вручную)", *m.gainDB)
		}
		row := "RX Gain/Усиление: " + val
		if m.gainSel == 0 {
			body = append(body, styleAccent.Render("> "+row))
		} else {
			body = append(body, "  "+row)
		}
		body = append(body, "",
			"AD9361 single RX gain / единое усиление приёма AD9361: 0..73 dB, step/шаг 1 dB.",
			"a restores automatic gain / возвращает автоматическое усиление.",
			"d resets defaults (auto) / сброс к значению по умолчанию.")
	}
	lines := []string{m.frameBox(title, body, m.width)}
	lines = append(lines, styleDim.Render(footer))
	if m.height > 0 && len(lines) > m.height {
		lines = lines[:m.height]
	}
	return strings.Join(lines, "\n")
}

func (m *model) View() string {
	if m.width <= 0 || m.height <= 0 {
		return "loading..."
	}
	if m.editingConn {
		return m.viewConnect()
	}
	if m.editingGain {
		return m.viewGain()
	}
	if m.editingSym {
		return m.viewSym()
	}
	if m.selectingCons {
		return m.viewConsSelection()
	}
	if m.showLegend {
		return m.viewLegend()
	}
	if m.mode == modeCompare {
		return m.viewCompare()
	}
	if m.mode == modeConstellation {
		return m.viewConstellation()
	}
	return m.viewLive()
}

func (m *model) connectInput(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.ContainsAny(trimmed, " \t") {
		m.setStatus("invalid URI / некорректный URI", true)
		return false
	}
	lower := strings.ToLower(trimmed)
	if lower == deviceHackrf || strings.HasPrefix(lower, deviceHackrf+":") {
		return m.connectDevice(deviceHackrf, hackrfURI)
	}
	uri := normalizeURI(trimmed)
	if uri == "" {
		m.setStatus("invalid URI / некорректный URI", true)
		return false
	}
	return m.connectDevice(deviceAntsdr, uri)
}

func (m *model) connectDevice(device, uri string) bool {
	cfg := m.config()
	cfg.Device = device
	cfg.URI = uri
	cfg.GainDB = m.gainDB
	if device == deviceHackrf && !m.rateExplicit && cfg.RateHz == 20e6 {
		cfg.RateHz = 10e6
		if cfg.BwHz > cfg.RateHz {
			cfg.BwHz = nearestHackrfBw(cfg.RateHz)
		}
	}
	if m.stream != nil {
		sameURI := device == deviceAntsdr && m.device == deviceAntsdr && m.uri == uri
		exclusiveHackrf := device == deviceHackrf && m.device == deviceHackrf
		if sameURI || exclusiveHackrf {
			m.stream.Stop()
			m.stream = nil
		}
	}
	label := uri
	if device == deviceHackrf {
		label = "HackRF USB"
	}
	m.setStatus("connecting / подключение: "+label, false)
	if err := applyDeviceConfig(cfg); err != nil {
		m.setStatus("connect failed / ошибка подключения: "+err.Error(), true)
		return false
	}
	next, err := startStream(cfg)
	if err != nil {
		m.setStatus("connect failed / ошибка подключения: "+err.Error(), true)
		return false
	}
	if m.stream != nil {
		m.stream.Stop()
	}
	m.stream = next
	m.device = device
	m.uri = uri
	m.rateHz = cfg.RateHz
	m.bwHz = cfg.BwHz
	if m.trackBwHz > m.rateHz {
		m.trackBwHz = m.rateHz
	}
	m.an = nil
	m.cons = nil
	m.lastSeq = 0
	m.streamErr = ""
	m.editingConn = false
	m.connManual = false
	m.setStatus("connected / подключено: "+label, false)
	return true
}

func (m *model) viewConnect() string {
	status := styleDim.Render("status: " + m.status)
	if m.statusErr {
		status = styleBad.Render("status: " + m.status)
	}
	if m.connManual {
		body := []string{
			styleAccent.Render("IP / URI / hackrf: ") + m.uriInput + "▌",
			status,
			"",
			"Enter — connect/подключиться   Esc — back/назад",
			"Ctrl+U — clear/очистить   Backspace — удалить символ",
			"",
			"hackrf — HackRF USB; Ethernet: ip:192.168.1.10; USB RNDIS: ip:192.168.2.1",
			"Можно ввести голый IP: 192.168.1.10 → ip:192.168.1.10",
		}
		lines := []string{m.frameBox("CONNECT / ПОДКЛЮЧЕНИЕ — MANUAL / ВРУЧНУЮ", body, m.width)}
		lines = append(lines, styleDim.Render("Enter apply/применить  Esc back/назад  Ctrl+U clear/очистить"))
		if m.height > 0 && len(lines) > m.height {
			lines = lines[:m.height]
		}
		return strings.Join(lines, "\n")
	}
	body := make([]string, 0, len(m.connItems)+7)
	for i, it := range m.connItems {
		text := it.Label
		if it.Device == deviceHackrf {
			if it.Detected {
				text += "  [detected / найден]"
			} else {
				text += "  [not detected / не найден]"
			}
		}
		if i == m.connSel {
			body = append(body, styleAccent.Render("> "+text))
		} else {
			body = append(body, "  "+text)
		}
	}
	body = append(body, "", status, "",
		"↑/↓ (j/k) — select/выбор   Enter — connect/подключиться",
		"e — edit IP/URI/ввести адрес   r — rescan/повторить поиск",
		"Esc — cancel/отмена",
	)
	lines := []string{m.frameBox("CONNECT / ПОДКЛЮЧЕНИЕ — SELECT / ВЫБОР", body, m.width)}
	lines = append(lines, styleDim.Render("↑/↓ select/выбор  Enter connect/подключить  e edit IP/URI  r rescan/поиск  Esc cancel/отмена"))
	if m.height > 0 && len(lines) > m.height {
		lines = lines[:m.height]
	}
	return strings.Join(lines, "\n")
}

func (m *model) viewLegend() string {
	head := styleAccent.Render
	body := []string{
		head("СОСТОЯНИЕ / STATE"),
		"  ● streaming / поток   ◌ waiting for IQ / ждём IQ   ● STREAM ERROR / ошибка потока",
		"  Center/Центр, Step/Шаг ←/→; TrackBW/Полоса — полоса анализа; Rate/Gain — АЦП/усил.",
		"",
		head("ПОДКЛЮЧЕНИЕ / CONNECTION"),
		"  Без аргументов автоматически ищется HackRF USB; иначе ANTSDR ip:192.168.1.10.",
		"  c — меню подключения: ↑/↓ выбор, Enter подключить, e ввести IP/URI, r повторный поиск",
		"  Пункты: HackRF USB, ANTSDR Ethernet ip:192.168.1.10, USB RNDIS ip:192.168.2.1, Manual",
		"  u — сразу USB RNDIS ANTSDR; Запуск HackRF: --device hackrf / --hackrf [--amp]",
		"  g — меню усиления: HackRF LNA/VGA/AMP; ANTSDR RX Gain / gain menu",
		"",
		head("МЕТРИКИ / METRICS"),
		"  Level/Уровень — peak PSD/пиковая плотность, dBFS/Hz; Noise/Шум — шумовой пол, dBFS/Hz",
		"  Power/Мощность — мощность в TrackBW без шума, dBFS; SNR/ОСШ — пик над шумом, дБ",
		"  w-3dB..w-20dB — ширина на -3/-6/-10/-20 дБ от вершины, MHz; n/a — ниже шума/no data",
		"  OBW99 — полоса с 99% мощности / occupied BW 99%, MHz",
		"  R10 — w-10dB / w-3dB; растёт с rolloff / grows with rolloff; n/a — нет данных",
		"",
		head("СРАВНЕНИЕ / COMPARE  (Tab)"),
		"  * имя/baseline; подсветка/selected; ↑/↓ выбор/select; Enter/b — база/baseline",
		"  dLevel/dPower/dSNR — разница с базой / delta vs baseline, дБ/dB",
		"  dR — разница R10; ShapeΔ — RMS разницы формы / shape RMS difference, дБ/dB",
		"  график/chart — выбранный − базовый / selected − baseline; оранжевый вверх/синий вниз",
		"",
		head("СОЗВЕЗДИЕ / CONSTELLATION  (p)"),
		"  p — звезда/constellation; m — меню модуляции / modulation menu (BPSK/QPSK/8PSK/16APSK/32APSK/CW)",
		"  k — меню код-рейта / FEC code-rate menu (? → 1/4 → 1/3 → 2/5 → 1/2 → 2/3 → 3/4 → 4/5 → 5/6 → 8/9 → 9/10)",
		"  n — символьная скорость (ширина канала) в МГц / symbol rate in MHz; 0/auto = авто; --symbol-rate",
		"  -/+ — полоса анализа TrackBW (работает в live и в созвездии) / tracking bandwidth, live and constellation",
		"  manual modulation / ручной выбор; Hint/Подсказка — colored blinking hint if another modulation fits better",
		"  Quality/Качество — 0..100% (higher=better; lowered on mismatch); EVM lower=better; SNR/ОСШ from EVM, dB",
		"  CW — немодулированная несущая (однотонная линия, без символьной скорости / single carrier)",
		"  Код-рейт FEC не меняет форму звезды и не определяется по ней; задайте вручную (k / --modcod, напр. qpsk-1/4)",
		"  [ / ] — период опроса/анализа (100..10000 мс, по умолчанию 250); --refresh-ms / refresh interval",
		"",
		head("КЛАВИШИ / KEYS"),
		"  ←/→ h/l — частота/tune; ↑/↓ — шаг/step (live) / выбор/select (compare); -/+ — BW",
		"  s — сохранить/save; p — созвездие/constellation; Tab — live↔compare; g — усиление/gain",
		"  r — обновить/reload; ? — легенда/legend; Esc — закрыть/close; q — выход/quit",
	}
	lines := []string{m.frameBox("ЛЕГЕНДА / LEGEND — МЕТРИКИ И ОБОЗНАЧЕНИЯ", body, m.width)}
	lines = append(lines, styleDim.Render("? / Esc close legend / закрыть легенду   q quit / выход"))
	if m.height > 0 && len(lines) > m.height {
		lines = lines[:m.height]
	}
	return strings.Join(lines, "\n")
}

var (
	styleBorder = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
	styleTitle  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("255"))
	styleDim    = lipgloss.NewStyle().Foreground(lipgloss.Color("244"))
	styleAccent = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("81"))
	styleGood   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("78"))
	styleWarn   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("214"))
	styleBad    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("203"))
	styleSel    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("255")).Background(lipgloss.Color("24"))
	styleBase   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("120"))
)

func (m *model) frameBox(title string, body []string, width int) string {
	if width < 24 {
		width = 24
	}
	inner := width - 4
	if inner < 1 {
		inner = 1
	}
	titleRunes := []rune(title)
	maxTitle := inner - 1
	if maxTitle < 1 {
		maxTitle = 1
	}
	if len(titleRunes) > maxTitle {
		titleRunes = titleRunes[:maxTitle]
	}
	titleText := string(titleRunes)
	fill := maxInt(0, inner-1-len([]rune(titleText)))
	top := styleBorder.Render("╭─ ") + styleTitle.Render(titleText) + styleBorder.Render(" "+strings.Repeat("─", fill)+"╮")
	lines := []string{top}
	for _, l := range body {
		w := lipgloss.Width(l)
		pad := inner - w
		if pad < 0 {
			pad = 0
		}
		lines = append(lines, styleBorder.Render("│ ")+l+strings.Repeat(" ", pad)+styleBorder.Render(" │"))
	}
	lines = append(lines, styleBorder.Render("╰"+strings.Repeat("─", inner+2)+"╯"))
	return strings.Join(lines, "\n")
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func humanFreq(hz float64) string {
	if hz >= 1e9 {
		return fmt.Sprintf("%.3f GHz", hz/1e9)
	}
	if hz >= 1e6 {
		return fmt.Sprintf("%.3f MHz", hz/1e6)
	}
	if hz >= 1e3 {
		return fmt.Sprintf("%.3f kHz", hz/1e3)
	}
	return fmt.Sprintf("%.0f Hz", hz)
}

func tuneStepLabel(hz float64) string {
	switch {
	case math.Abs(hz-1e3) < 1:
		return "1 kHz"
	case math.Abs(hz-1e6) < 1:
		return "1 MHz"
	case math.Abs(hz-10e6) < 1:
		return "10 MHz"
	}
	return humanFreq(hz)
}

func axisLine(margin, plotCols int, span float64, centerLabel bool) string {
	buf := make([]rune, plotCols)
	for i := range buf {
		buf[i] = ' '
	}
	left := fmt.Sprintf("%+.2f MHz", -span/2e6)
	right := fmt.Sprintf("%+.2f MHz", span/2e6)
	copy(buf, []rune(left))
	if centerLabel {
		mid := "0"
		pos := (plotCols - len(mid)) / 2
		if pos > len(left) {
			copy(buf[pos:], []rune(mid))
		}
	}
	pos := plotCols - len(right)
	if pos >= 0 && pos >= len(left) {
		copy(buf[pos:], []rune(right))
	}
	return strings.Repeat(" ", margin) + string(buf)
}

// renderSpectrum draws a block-character spectrum inside a fixed area.
func renderSpectrum(a *Analysis, trackBw float64, innerW, innerH int) []string {
	margin := 7
	plotCols := innerW - margin
	if plotCols < 10 || innerH < 3 {
		return []string{"terminal too small"}
	}
	floor := -40.0
	if a != nil {
		noiseRel := a.Metrics.NoiseDB - a.Metrics.LevelDB
		floor = math.Min(noiseRel-5.0, -10.0)
		if floor < -70.0 {
			floor = -70.0
		}
	}
	top := 2.0

	heightCells := make([]float64, plotCols)
	if a != nil && len(a.FreqHz) > 1 {
		fMin := -trackBw / 2
		for c := range plotCols {
			f0 := fMin + trackBw*float64(c)/float64(plotCols)
			f1 := fMin + trackBw*float64(c+1)/float64(plotCols)
			lo := lowerBound(a.FreqHz, f0)
			hi := upperBound(a.FreqHz, f1)
			if hi <= lo {
				mid := (lo + hi) / 2
				if mid >= len(a.FreqHz) {
					mid = len(a.FreqHz) - 1
				}
				if mid < 0 {
					mid = 0
				}
				lo, hi = mid, mid+1
			}
			maxDB := a.SpectrumDB[lo]
			for i := lo + 1; i < hi; i++ {
				if a.SpectrumDB[i] > maxDB {
					maxDB = a.SpectrumDB[i]
				}
			}
			rel := maxDB - a.Metrics.LevelDB
			hn := (rel - floor) / (top - floor)
			if hn < 0 {
				hn = 0
			}
			if hn > 1 {
				hn = 1
			}
			heightCells[c] = hn * float64(innerH)
		}
	}

	blocks := []rune{' ', '▁', '▂', '▃', '▄', '▅', '▆', '▇', '█'}
	colors := []string{"63", "51", "46", "220"}
	styles := make([]lipgloss.Style, len(colors))
	for i, c := range colors {
		styles[i] = lipgloss.NewStyle().Foreground(lipgloss.Color(c))
	}
	lines := make([]string, 0, innerH+1)
	for r := range innerH {
		var sb strings.Builder
		fromBottom := innerH - 1 - r
		if r == 0 {
			sb.WriteString(styleDim.Render(fmt.Sprintf("%5.1f │", 0.0)))
		} else if r == innerH-1 {
			sb.WriteString(styleDim.Render(fmt.Sprintf("%5.0f │", floor)))
		} else {
			sb.WriteString(styleDim.Render("      │"))
		}
		band := fromBottom * len(colors) / innerH
		if band >= len(colors) {
			band = len(colors) - 1
		}
		for c := range plotCols {
			fill := heightCells[c] - float64(fromBottom)
			if fill <= 0 {
				sb.WriteByte(' ')
				continue
			}
			if fill > 1 {
				fill = 1
			}
			idx := int(math.Round(fill * 8))
			if idx < 1 {
				idx = 1
			}
			if idx > 8 {
				idx = 8
			}
			sb.WriteString(styles[band].Render(string(blocks[idx])))
		}
		lines = append(lines, sb.String())
	}
	lines = append(lines, axisLine(margin, plotCols, trackBw, true))
	return lines
}

func renderDiffChart(xs, diff []float64, innerW, innerH int) []string {
	margin := 7
	plotCols := innerW - margin
	if plotCols < 10 {
		return []string{"terminal too small"}
	}
	if innerH < 3 {
		innerH = 3
	}
	if innerH%2 == 0 {
		innerH--
	}
	mid := innerH / 2
	posRows := mid
	maxAbs := 1.0
	for _, d := range diff {
		if math.Abs(d) > maxAbs {
			maxAbs = math.Abs(d)
		}
	}
	// round the scale up to a readable value
	mag := math.Pow(10, math.Floor(math.Log10(maxAbs)))
	scaledMax := maxAbs / mag
	switch {
	case scaledMax <= 1:
		scaledMax = 1
	case scaledMax <= 2:
		scaledMax = 2
	case scaledMax <= 5:
		scaledMax = 5
	default:
		scaledMax = 10
	}
	maxAbs = scaledMax * mag

	cells := make([]float64, plotCols)
	signs := make([]int, plotCols)
	if len(xs) > 1 && len(diff) == len(xs) {
		x0, x1 := xs[0], xs[len(xs)-1]
		for c := range plotCols {
			xa := x0 + (x1-x0)*float64(c)/float64(plotCols)
			xb := x0 + (x1-x0)*float64(c+1)/float64(plotCols)
			lo := sortSearchFloat(xs, xa)
			hi := sortSearchFloat(xs, xb)
			if hi <= lo {
				hi = lo + 1
			}
			if hi > len(diff) {
				hi = len(diff)
			}
			best := 0.0
			for i := lo; i < hi; i++ {
				if math.Abs(diff[i]) > math.Abs(best) {
					best = diff[i]
				}
			}
			if best != 0 {
				signs[c] = 1
				if best < 0 {
					signs[c] = -1
				}
				cells[c] = math.Abs(best) / maxAbs * float64(posRows)
			}
		}
	}

	blocks := []rune{' ', '▁', '▂', '▃', '▄', '▅', '▆', '▇', '█'}
	posStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("214"))
	negStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("51"))
	lines := make([]string, 0, innerH+1)
	for r := range innerH {
		var sb strings.Builder
		switch {
		case r == 0:
			sb.WriteString(styleDim.Render(fmt.Sprintf("%+5.1f │", maxAbs)))
		case r == mid:
			sb.WriteString(styleDim.Render("    0 │"))
		case r == innerH-1:
			sb.WriteString(styleDim.Render(fmt.Sprintf("%+5.1f │", -maxAbs)))
		default:
			sb.WriteString(styleDim.Render("      │"))
		}
		if r == mid {
			sb.WriteString(styleDim.Render(strings.Repeat("─", plotCols)))
		} else {
			for c := range plotCols {
				var fill float64
				if r < mid && signs[c] > 0 {
					d := mid - r
					fill = cells[c] - float64(d-1)
				} else if r > mid && signs[c] < 0 {
					d := r - mid
					fill = cells[c] - float64(d-1)
				}
				if fill <= 0 {
					sb.WriteByte(' ')
					continue
				}
				if fill > 1 {
					fill = 1
				}
				idx := int(math.Round(fill * 8))
				if idx < 1 {
					idx = 1
				}
				if idx > 8 {
					idx = 8
				}
				if r < mid {
					sb.WriteString(posStyle.Render(string(blocks[idx])))
				} else {
					sb.WriteString(negStyle.Render(string(blocks[idx])))
				}
			}
		}
		lines = append(lines, sb.String())
	}
	span := 0.0
	if len(xs) > 1 {
		span = 2 * math.Max(math.Abs(xs[0]), math.Abs(xs[len(xs)-1]))
	}
	lines = append(lines, axisLine(margin, plotCols, span, true))
	return lines
}

func lowerBound(a []float64, v float64) int {
	lo, hi := 0, len(a)
	for lo < hi {
		mid := (lo + hi) / 2
		if a[mid] < v {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo
}

func upperBound(a []float64, v float64) int {
	lo, hi := 0, len(a)
	for lo < hi {
		mid := (lo + hi) / 2
		if a[mid] <= v {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo
}

func sortSearchFloat(a []float64, v float64) int {
	return lowerBound(a, v)
}

func (m *model) viewLive() string {
	w := m.width
	inner := maxInt(20, w-4)

	var header []string
	gainText := "unchanged / без изменений"
	if m.gainDB != nil {
		gainText = fmt.Sprintf("%.1f dB", *m.gainDB)
	}
	header = append(header, fmt.Sprintf("Center/Центр %-14s  Step/Шаг %-7s  TrackBW/Полоса %-9s  Rate %-10s",
		fmt.Sprintf("%.6f MHz", m.centerHz/1e6), tuneStepLabel(m.stepHz),
		fmt.Sprintf("%.3f MHz", m.trackBwHz/1e6), fmt.Sprintf("%.2f MS/s", m.rateHz/1e6)))
	state := ""
	if m.streamErr != "" {
		state = styleBad.Render("● STREAM ERROR / ошибка потока")
	} else if m.an == nil {
		state = styleAccent.Render("◌ waiting for IQ / ждём IQ")
	} else {
		state = styleGood.Render("● streaming / поток")
	}
	deviceLine := fmt.Sprintf("URI %s  Gain/Усил. %s", m.uri, gainText)
	if m.device == deviceHackrf {
		ampText := "off"
		if m.amp {
			ampText = "on"
		}
		deviceLine = fmt.Sprintf("Device/Устр. HackRF USB  LNA/МШУ %.0f dB  VGA/ПЧ %.0f dB  AMP/УМ %s", m.lnaDB, m.vgaDB, ampText)
	}
	header = append(header, state+"  "+styleDim.Render(deviceLine))

	// metrics
	var metricLines []string
	if m.an == nil {
		metricLines = []string{styleDim.Render("No spectrum yet / нет спектра — waiting for IQ / ждём IQ...")}
	} else {
		mt := m.an.Metrics
		metricLines = append(metricLines,
			fmt.Sprintf("Level/Уровень %8.2f dBFS/Hz  Power/Мощн. %8.2f dBFS  SNR/ОСШ %6.2f dB",
				mt.LevelDB, mt.PowerDB, mt.SnrDB))
		metricLines = append(metricLines,
			fmt.Sprintf("Noise/Шум %8.2f dBFS/Hz  Center/Центр %+8.3f MHz  w-3dB %8s MHz",
				mt.NoiseDB, mt.CenterOffsetHz/1e6, fmtPtr(mt.Width3Hz, 1e6, 3)))
		r10 := "n/a"
		if mt.Width3Hz != nil && mt.Width10Hz != nil && *mt.Width3Hz > 0 {
			r10 = fmt.Sprintf("%.3f", *mt.Width10Hz / *mt.Width3Hz)
		}
		metricLines = append(metricLines,
			fmt.Sprintf("w-6dB %8s  w-10dB %8s  w-20dB %8s  OBW99 %8s MHz  R10=%s",
				fmtPtr(mt.Width6Hz, 1e6, 3), fmtPtr(mt.Width10Hz, 1e6, 3),
				fmtPtr(mt.Width20Hz, 1e6, 3), fmtPtr(mt.Obw99Hz, 1e6, 3), r10))
	}

	// layout heights
	used := 7 + 5 + 3
	chartH := clampInt(m.height-used, 5, 24)
	if chartH < 3 {
		chartH = 3
	}
	chartBody := renderSpectrum(m.an, m.trackBwHz, inner, chartH)
	chart := m.frameBox(fmt.Sprintf("SPECTRUM/СПЕКТР  ±%.3f MHz  (dB rel. peak/отн. пика)", m.trackBwHz/2e6), chartBody, w)
	metrics := m.frameBox("METRICS / МЕТРИКИ  (? = legend/легенда)", metricLines, w)

	footer := styleDim.Render(fmt.Sprintf("←/→ tune/частота  [1] 1 kHz  [2] 1 MHz  [3] 10 MHz  ↑/↓ step/шаг  -/+ TrackBW/полоса  [ ] poll/опрос %d ms", m.refreshMS)) + "\n" +
		styleDim.Render("s save/сохр.  c conn/подкл  u USB  g gain/усил  p const/созвездие  Tab cmp/сравн.  ? legend/легенда  q quit/выход")
	status := styleDim.Render(m.status)
	if m.statusErr {
		status = styleBad.Render(m.status)
	} else if strings.HasPrefix(m.status, "saved") {
		status = styleGood.Render(m.status)
	}

	title := "ANTSDR E310"
	if m.device == deviceHackrf {
		title = "HACKRF ONE"
	}
	parts := []string{
		m.frameBox(title+"  ·  LIVE SPECTRUM / СПЕКТР", header, w),
		chart,
		metrics,
		status,
		footer,
	}
	return strings.Join(parts, "\n")
}

func (m *model) viewConsSelection() string {
	title := "CONSTELLATION / СОЗВЕЗДИЕ — MODULATION / МОДУЛЯЦИЯ"
	current := "?"
	if mod := modOrder(m.modMode); mod > 0 {
		current = modulationName(mod)
	}
	if m.consMenuRate {
		title = "CONSTELLATION / СОЗВЕЗДИЕ — CODE RATE / КОД-РЕЙТ (FEC)"
		current = "? / auto (not detected / не определяется)"
		if m.codeRate != "" {
			current = m.codeRate
		}
	}
	body := []string{styleDim.Render("Current/Сейчас: " + current), ""}
	if m.consMenuRate {
		for i, rate := range codeRateList {
			label := "? / auto (unknown / неизвестно)"
			if rate != "" {
				label = rate
			}
			if i == m.consMenuSel {
				body = append(body, styleAccent.Render("> "+label))
			} else {
				body = append(body, "  "+label)
			}
		}
		body = append(body, "", "FEC code rate is not detected from the constellation; it is a manual modcod label.",
			"Код-рейт FEC не определяется по созвездию; это ручная метка модкода.")
	} else {
		labels := []string{
			"BPSK (2-PSK)",
			"QPSK (4-PSK)",
			"8PSK",
			"16APSK (4+12)",
			"32APSK (4+12+16)",
			"CW — unmodulated carrier / немодулированная несущая",
		}
		for i, label := range labels {
			if i == m.consMenuSel {
				body = append(body, styleAccent.Render("> "+label))
			} else {
				body = append(body, "  "+label)
			}
		}
		body = append(body, "", "Manual modulation selection; if another modulation fits better, a colored blinking hint is shown.",
			"Ручной выбор модуляции; если другая модуляция подходит лучше, показывается цветная мигающая подсказка.")
	}
	lines := []string{m.frameBox(title, body, m.width)}
	lines = append(lines, styleDim.Render("↑/↓ (j/k) — select/выбор   Enter — apply/применить   Esc — cancel/отмена"))
	if m.height > 0 && len(lines) > m.height {
		lines = lines[:m.height]
	}
	return strings.Join(lines, "\n")
}

func renderConstellation(c *Constellation, innerW, innerH int) []string {
	if c == nil || len(c.Points) == 0 {
		return []string{"waiting for IQ / ждём IQ..."}
	}
	margin := 7
	rows := innerH
	if rows < 4 {
		rows = 4
	}
	availCols := innerW - margin
	cols := availCols
	if cols > rows*2 {
		cols = rows * 2
	}
	if cols < 8 {
		cols = 8
	}
	leftPad := 0
	if availCols > cols {
		leftPad = (availCols - cols) / 2
	}
	dotsW, dotsH := cols*2, rows*4
	lim := 1.5
	masks := make([][]uint8, rows)
	for r := range masks {
		masks[r] = make([]uint8, cols)
	}
	dotBits := [2][4]uint8{
		{0x01, 0x02, 0x04, 0x40},
		{0x08, 0x10, 0x20, 0x80},
	}
	for _, p := range c.Points {
		x := real(p) / lim
		y := imag(p) / lim
		if x < -1 || x > 1 || y < -1 || y > 1 {
			continue
		}
		dx := int(math.Round((x + 1) * 0.5 * float64(dotsW-1)))
		dy := int(math.Round((1 - y) * 0.5 * float64(dotsH-1)))
		dx = clampInt(dx, 0, dotsW-1)
		dy = clampInt(dy, 0, dotsH-1)
		masks[dy/4][dx/2] |= dotBits[dx&1][dy&3]
	}
	lines := make([]string, 0, rows+1)
	for r := range rows {
		label := "      │"
		switch {
		case r == 0:
			label = fmt.Sprintf("%+5.1f │", lim)
		case r == rows/2:
			label = "   0.0 │"
		case r == rows-1:
			label = fmt.Sprintf("%+5.1f │", -lim)
		}
		var sb strings.Builder
		for col := range cols {
			ch := ' '
			if mask := masks[r][col]; mask != 0 {
				ch = rune(0x2800 + int(mask))
			}
			sb.WriteRune(ch)
		}
		lines = append(lines, styleDim.Render(label)+strings.Repeat(" ", leftPad)+styleAccent.Render(sb.String()))
	}
	lines = append(lines, styleDim.Render(fmt.Sprintf("%s└ I → (+/-%.1f, Q ↑)", strings.Repeat(" ", margin+leftPad), lim)))
	return lines
}

func (m *model) viewConstellation() string {
	w := m.width
	inner := maxInt(24, w-4)
	var header []string
	header = append(header, fmt.Sprintf("Center/Центр %-14s  Step/Шаг %-7s  TrackBW/Полоса %-9s  Rate %-10s",
		fmt.Sprintf("%.6f MHz", m.centerHz/1e6), tuneStepLabel(m.stepHz),
		fmt.Sprintf("%.3f MHz", m.trackBwHz/1e6), fmt.Sprintf("%.2f MS/s", m.rateHz/1e6)))
	state := ""
	if m.streamErr != "" {
		state = styleBad.Render("● STREAM ERROR / ошибка потока")
	} else if m.cons == nil {
		state = styleAccent.Render("◌ waiting for components / ждём компоненты")
	} else {
		state = styleGood.Render("● streaming / поток")
	}
	gainText := "unchanged / без изменений"
	if m.gainDB != nil {
		gainText = fmt.Sprintf("%.1f dB", *m.gainDB)
	}
	deviceLine := fmt.Sprintf("URI %s  Gain/Усил. %s", m.uri, gainText)
	if m.device == deviceHackrf {
		ampText := "off"
		if m.amp {
			ampText = "on"
		}
		deviceLine = fmt.Sprintf("Device/Устр. HackRF USB  LNA/МШУ %.0f dB  VGA/ПЧ %.0f dB  AMP/УМ %s", m.lnaDB, m.vgaDB, ampText)
	}
	header = append(header, state+"  "+styleDim.Render(deviceLine))

	var infoLines []string
	if m.cons == nil {
		infoLines = []string{styleDim.Render("No constellation yet / нет созвездия — waiting for IQ / ждём IQ...")}
	} else {
		c := m.cons
		modcod := constellationModcodText(m.modMode, m.codeRate, c)
		qualWord := "POOR/ПЛОХО"
		if c.Quality >= 0.8 {
			qualWord = "GOOD/ХОРОШО"
		} else if c.Quality >= 0.5 {
			qualWord = "FAIR/НОРМ"
		}
		modLine := fmt.Sprintf("Mod/Модуляция: %s  Modcod/Модкод: %s", c.Modulation, modcod)
		if c.Hint != "" {
			hintStyle := styleWarn
			if (time.Now().UnixMilli()/500)%2 == 0 {
				hintStyle = styleBad
			}
			modLine += hintStyle.Render(fmt.Sprintf("  ! Hint/Подсказка: похоже/looks like %s", c.Hint))
		}
		infoLines = append(infoLines, modLine)
		if c.Order == 1 {
			infoLines = append(infoLines,
				fmt.Sprintf("Carrier/Несущая: %+.3f kHz  CW (no symbol rate/без симв. скорости)  Points/Точек %d",
					c.OffsetHz/1e3, len(c.Points)),
				fmt.Sprintf("Quality/Качество: %.0f%% (%s)  EVM n/a  SNR/ОСШ n/a  M CW",
					c.Quality*100, qualWord))
		} else {
			rateSrc := "auto/авто"
			if !c.RateAuto {
				rateSrc = "manual/вручную"
			}
			if c.Direct {
				rateSrc += ", raw/напрямую"
			}
			infoLines = append(infoLines,
				fmt.Sprintf("Symbol rate/Симв. скор.: %.6f MS/s (%s)  SPS %.2f  Offset/Сдвиг %+.3f kHz",
					c.SymbolRateHz/1e6, rateSrc, c.Sps, c.OffsetHz/1e3),
				fmt.Sprintf("Quality/Качество: %.0f%% (%s)  EVM %.2f%% (lower/меньше→better/лучше)  SNR/ОСШ %.2f dB",
					c.Quality*100, qualWord, c.Evm*100, c.SnrDB),
				fmt.Sprintf("Rel/Отн. %.3f  M %d  Points/Точек %d", c.RelErr, c.Order, len(c.Points)))
		}
	}
	chartH := clampInt(m.height-16, 6, 26)
	chartBody := renderConstellation(m.cons, inner, chartH)
	chart := m.frameBox("CONSTELLATION / СОЗВЕЗДИЕ  I→ Q↑  ±1.5 (RMS=1)", chartBody, w)
	info := m.frameBox("MODULATION / МОДУЛЯЦИЯ  (? = legend/легенда)", infoLines, w)

	status := styleDim.Render(m.status)
	if m.statusErr {
		status = styleBad.Render(m.status)
	}
	footer := styleDim.Render(fmt.Sprintf("←/→ tune/частота  [1] 1 kHz  [2] 1 MHz  [3] 10 MHz  ↑/↓ step/шаг  [ ] poll/опрос %d ms", m.refreshMS)) + "\n" +
		styleDim.Render("m mod/модул.  k FEC/код-рейт  n symbol rate/симв. скор.  -/+ TrackBW/полоса  c conn/подкл  u USB  g gain/усил  p live/спектр  ? legend/легенда  q quit/выход")
	title := "ANTSDR E310"
	if m.device == deviceHackrf {
		title = "HACKRF ONE"
	}
	parts := []string{
		m.frameBox(title+"  ·  CONSTELLATION / СОЗВЕЗДИЕ", header, w),
		info,
		chart,
		status,
		footer,
	}
	return strings.Join(parts, "\n")
}

func truncateName(s string, width int) string {
	r := []rune(s)
	if len(r) <= width {
		return s
	}
	if width <= 1 {
		return string(r[:width])
	}
	return string(r[:width-1]) + "…"
}

func (m *model) viewCompare() string {
	w := m.width
	inner := maxInt(30, w-4)
	lines := []string{}
	lines = append(lines, m.frameBox("COMPARE SAVED SHAPES / СРАВНЕНИЕ ФОРМ", []string{
		styleDim.Render(fmt.Sprintf("dir/папка: %s  ·  %d shape(s)/форм  ·  baseline/база: %s", m.dir, len(m.shapes), func() string {
			if len(m.shapes) == 0 {
				return "-"
			}
			return filepath.Base(m.shapes[m.base].Path)
		}())),
	}, w))
	if len(m.shapes) == 0 {
		lines = append(lines, styleBad.Render("No saved shapes / нет сохранённых форм (*.json format antsdr-shape-v1) в "+m.dir))
		lines = append(lines, "", styleDim.Render("Tab live/спектр  r reload/обновить  ? legend/легенда  q quit/выход"))
		return strings.Join(lines, "\n")
	}

	maxRows := clampInt(m.height-19, 3, 12)
	start := 0
	if m.sel >= maxRows {
		start = m.sel - maxRows + 1
	}
	end := start + maxRows
	if end > len(m.shapes) {
		end = len(m.shapes)
	}
	nameW := inner - (2 + 7 + 7 + 6 + 6 + 6 + 5 + 7 + 7 + 6 + 6 + 6 + 11)
	nameW = clampInt(nameW, 10, 40)
	headerEn := fmt.Sprintf("%-*s %7s %7s %6s %6s %6s %5s %7s %7s %6s %6s %6s",
		nameW+2, "signal", "Level", "Power", "SNR", "w3", "w10", "R10",
		"dLevel", "dPower", "dSNR", "dR", "ShapeΔ")
	headerRu := fmt.Sprintf("%-*s %7s %7s %6s %6s %6s %5s %7s %7s %6s %6s %6s",
		nameW+2, "имя", "Уровень", "Мощн.", "ОСШ", "w3", "w10", "R10",
		"ΔУров.", "ΔМощ.", "ΔОСШ", "ΔR", "ΔФорма")
	body := []string{styleDim.Render(headerEn), styleDim.Render(headerRu)}
	base := m.shapes[m.base].Shape
	for i := start; i < end; i++ {
		e := m.shapes[i]
		cmp := CompareShapes(base, e.Shape)
		dR := "n/a"
		if cmp.DeltaR != nil {
			dR = fmt.Sprintf("%+6.2f", *cmp.DeltaR)
		}
		r10 := "n/a"
		if cmp.OtherR != nil {
			r10 = fmt.Sprintf("%.2f", *cmp.OtherR)
		}
		shapeD := "n/a"
		if !math.IsNaN(cmp.ShapeRMS) {
			shapeD = fmt.Sprintf("%.2f", cmp.ShapeRMS)
		}
		mark := "  "
		if i == m.base {
			mark = "* "
		}
		name := truncateName(filepath.Base(e.Path), nameW)
		row := fmt.Sprintf("%s%-*s %7.2f %7.2f %6.2f %6s %6s %5s %+7.2f %+7.2f %+6.2f %6s %6s",
			mark, nameW, name,
			e.Shape.LevelDB, e.Shape.PowerDB, e.Shape.SnrDB,
			fmtPtr(e.Shape.Width3Hz, 1e6, 2), fmtPtr(e.Shape.Width10Hz, 1e6, 2),
			r10, cmp.DeltaLevel, cmp.DeltaPower, cmp.DeltaSNR, dR, shapeD)
		if i == m.sel {
			row = styleSel.Render(row)
		} else if i == m.base {
			row = styleBase.Render(row)
		}
		body = append(body, row)
	}
	if len(m.shapes) > maxRows {
		body = append(body, styleDim.Render(fmt.Sprintf("… %d–%d of %d  (↑/↓ scroll/прокрутка)", start+1, end, len(m.shapes))))
	}
	lines = append(lines, m.frameBox("DELTAS vs BASELINE / ОТЛИЧИЯ ОТ БАЗЫ", body, w))

	if m.sel < len(m.shapes) {
		cmp := CompareShapes(base, m.shapes[m.sel].Shape)
		baseName := filepath.Base(m.shapes[m.base].Path)
		selName := filepath.Base(m.shapes[m.sel].Path)
		dR := "n/a"
		if cmp.DeltaR != nil {
			dR = fmt.Sprintf("%+.3f", *cmp.DeltaR)
		}
		shapeText := "n/a"
		if !math.IsNaN(cmp.ShapeRMS) {
			shapeText = fmt.Sprintf("RMS %.2f dB, max %.2f dB", cmp.ShapeRMS, cmp.ShapeMax)
		}
		sel := m.shapes[m.sel].Shape
		detail := []string{
			fmt.Sprintf("Baseline/База: %s", truncateName(baseName, inner-18)),
			fmt.Sprintf("Selected/Выбрано: %s", truncateName(selName, inner-18)),
			fmt.Sprintf("Widths/Ширины: w3 %s  w6 %s  w10 %s  w20 %s  OBW99 %s MHz",
				fmtPtr(sel.Width3Hz, 1e6, 2), fmtPtr(sel.Width6Hz, 1e6, 2),
				fmtPtr(sel.Width10Hz, 1e6, 2), fmtPtr(sel.Width20Hz, 1e6, 2),
				fmtPtr(sel.Obw99Hz, 1e6, 2)),
			fmt.Sprintf("Δ Level/Уровень %+.2f dBFS/Hz  Δ Power/Мощн. %+.2f dB  Δ SNR/ОСШ %+.2f dB",
				cmp.DeltaLevel, cmp.DeltaPower, cmp.DeltaSNR),
			fmt.Sprintf("Δ R10 %s   Shape/Форма: %s", dR, shapeText),
		}
		lines = append(lines, m.frameBox("DIFFERENCE / РАЗНИЦА", detail, w))

		xs, diff := ShapeDiffCurve(base, m.shapes[m.sel].Shape, 320)
		if len(xs) > 1 {
			chartRows := clampInt(m.height-len(lines)-8, 5, 11)
			if chartRows >= 3 {
				chLines := renderDiffChart(xs, diff, inner, chartRows)
				lines = append(lines, m.frameBox("ROLLOFF SHAPE DIFFERENCE / РАЗНИЦА ФОРМЫ  (selected − baseline, dB)", chLines, w))
			}
		}
	}
	lines = append(lines, styleDim.Render("↑/↓ select/выбор  Enter/b baseline/база  r reload/обновить  Tab live/спектр  ? legend/легенда  q quit/выход"))
	return strings.Join(lines, "\n")
}
