[English](TUI.md) | [Русский](TUI.ru.md)

# ANTSDR E310 and HackRF One — spectrum and rolloff comparison TUI (Go)

Go implementation of the terminal spectrum analyzer. It connects to **ANTSDR** via `iio_attr` / `iio_readdev` over IP/USB (SC16 format) and to **HackRF One** over USB via `hackrf_transfer` (CS8 format), shows a live spectrum in the terminal, saves the signal shape to JSON, and compares several saved signals. The connection can be changed on the fly. Labels and the legend are in English and Russian; `?` opens the legend.

## Double-click launch

No separate scripts or shortcuts are needed: run the binaries themselves.

**Linux / CachyOS** — build the binary and double-click it:

```sh
go build -o spectrum-go .
```

Command-line arguments are optional. Without explicit connection flags (`--device`, `--hackrf`, `--uri`, `--usb`) the utility auto-detects HackRF USB via `hackrf_info`:

- HackRF found — connects to HackRF immediately (default sample rate 10 MHz);
- HackRF not found — tries ANTSDR at the default `ip:192.168.1.10`;
- if the connection fails, the TUI still opens and shows the **connection menu** with the error text; the found device is marked `[detected / найден]`, and HackRF, ANTSDR Ethernet, ANTSDR USB RNDIS and manual IP/URI entry are available.

In the menu: `↑/↓` or `j/k` — select, `Enter` — connect, `e` — enter IP/URI manually, `r` — rescan devices, `Esc` — close the menu. A failed attempt leaves the menu open with the error; `c` opens the menu again. In manual entry `Enter` — connect, `Esc` — back to the list, `Ctrl+U` — clear the line.

The binary checks whether it has a terminal: if launched from a file manager without one, it reopens itself in one of the installed emulators (`x-terminal-emulator`, `konsole`, `gnome-terminal`, `kitty`, `alacritty`, `xfce4-terminal`, `xterm`, `foot`). Only the executable bit is required (`chmod +x` on the built binary). If your file manager does not launch ELF files on double-click, choose "Open in Terminal" or run from a terminal:

```sh
# ANTSDR over Ethernet
./spectrum-go --freq 950e6 --gain 20 --dir .

# HackRF One over USB
./spectrum-go --hackrf --rate 10e6 --freq 950e6 --dir .
```

**Windows** — build and double-click `spectrum-go.exe`:

```sh
GOOS=windows GOARCH=amd64 go build -o spectrum-go.exe .
```

The console `.exe` opens a console window itself on double-click; on an initial connection error the utility does not close but opens the connection menu, as on Linux. Put `iio_readdev.exe`/`iio_attr.exe` (for ANTSDR), `hackrf_info.exe` (for HackRF auto-detection) and `hackrf_transfer.exe` (for HackRF capture) next to the `.exe` (the program searches the executable directory), in `PATH`, or pass `--tools-dir`.

By default shapes are saved to the current directory; `--dir` sets the directory. The interface and labels in all panels, the comparison table and the legend are in English and Russian.

## Connection: ANTSDR IP/USB and HackRF USB

![Connection dialog](images/connect.png)

### ANTSDR E310

- **Ethernet** default: `ip:192.168.1.10` (mask `255.255.255.0`).
- **USB RNDIS**: board `192.168.2.1`, host `192.168.2.10`; URI `ip:192.168.2.1`. Press `u` in live mode for a quick switch or start with `--usb`.
- **libiio USB backend**: if available in your build/firmware, enter `usb:` or start with `--uri usb:`.
- Capture uses `iio_readdev`, tuning uses `iio_attr`. `--gain` sets the manual ANTSDR gain, `--bw` sets the analog bandwidth (up to 56 MHz).

### HackRF One over USB

You need `hackrf_info` for auto-detection and `hackrf_transfer` for capture (package `hackrf` / `hackrf-tools`; on Windows `hackrf_info.exe` and `hackrf_transfer.exe`). Launch:

```sh
./spectrum-go --device hackrf --rate 10e6 --freq 950e6 --lna 0 --vga 0
```

- `--device hackrf` or the short `--hackrf` selects the HackRF USB backend;
- `--rate` — 2..20 MHz (default 10 MHz for HackRF, 20 MHz for ANTSDR; an explicit `--rate` wins);
- `--freq` — frequency 1..6000 MHz;
- `--lna` — LNA 0..40 dB (step 8 dB, default 0), `--vga` — VGA 0..62 dB (step 2 dB, default 0), `--amp` — enable the RF amplifier;
- `--bw` — baseband filter bandwidth; the value is rounded to the nearest supported HackRF one (1.75..28 MHz);
- `--gain` is not used for HackRF — use `--lna/--vga/--amp`;
- the HackRF stream is signed 8-bit IQ (CS8), normalized in the analyzer to the same full-scale as SC16 ANTSDR, so metrics and saved JSON are comparable across devices;
- when retuning (`←/→`) `hackrf_transfer` restarts at the new frequency (the HackRF CLI cannot change frequency in flight); on stop the process exits gracefully so the USB device is released;
- for HackRF the top bar shows `HACKRF ONE`, `Device/Устр. HackRF USB`, `LNA/МШУ`, `VGA/ПЧ`, `AMP/УМ`; saved JSON has `uri` = `"hackrf"`.

### Changing connection on the fly

When switching to HackRF from the menu without an explicit `--rate`, the sample rate becomes 10 MHz. If the initial connection failed, the connection menu is already open with the error; the detected HackRF is selected automatically.

Press `c` in live mode to open the connection menu:

- **HackRF One USB (hackrf)** — marked `[detected / найден]` or `[not detected / не найден]`;
- **ANTSDR E310 Ethernet** — `ip:192.168.1.10`;
- **ANTSDR E310 USB RNDIS** — `ip:192.168.2.1` (host `192.168.2.10`);
- **ANTSDR custom** — the current non-standard URI, if used;
- **Manual IP / URI...** — manual entry (you can enter `hackrf`, an IP or a URI; a bare IP becomes `ip:<IP>`).

`↑/↓` or `j/k` — select, `Enter` — connect, `e` — manual entry, `r` — rerun auto-detection (`hackrf_info`), `Esc` — close. On connect the utility reapplies the current frequency, sample rate, bandwidth and gain/gains to the selected device and restarts the IQ stream. If the new connection fails, the menu stays open and shows the error; for ANTSDR the old stream keeps running.

ANTSDR launch flags:

```sh
./spectrum-go --uri ip:192.168.1.10 --freq 950e6 --gain 20
./spectrum-go --usb --freq 950e6 --gain 20
```

## Live mode

![Live ANTSDR spectrum in Go TUI](images/live-go.png)

This is live mode (a real stream from ANTSDR E310). The top bar shows the center frequency, tuning step, tracking bandwidth, sample rate, device and gain/gains. For HackRF the title changes to `HACKRF ONE`:

![Live HackRF One spectrum in Go TUI](images/live-hackrf.png)

The test frame has no useful modem signal: only the noise floor and a narrow central peak at the tuning frequency (LO/DC residual), so the metrics show a low SNR. When a modem signal is present at the expected frequency, its spectrum will be visible.

At the bottom are the current frame metrics and control hints:

| Key | Action |
|---|---|
| `1` / `2` / `3` | tuning step 1 kHz / 1 MHz / 10 MHz |
| `←` / `→` or `h` / `l` | shift RX LO by the selected step |
| `↑` / `↓` | change step |
| `-` / `+` | decrease/increase tracking bandwidth by 1 MHz |
| `s` | save the signal shape to `--dir` |
| `g` | gain menu: HackRF `LNA`/`VGA`/`AMP`; ANTSDR manual `RX Gain` (`a` restores auto) |
| `p` | constellation view (auto BPSK/QPSK/8PSK/16APSK/32APSK/CW; press again for live) |
| `m` / `k` | modulation `AUTO/BPSK/QPSK/8PSK/16APSK/32APSK/CW` / FEC code-rate label |
| `n` | symbol rate (channel width) in MHz, e.g. `3`; `0`/`auto` = auto; `--symbol-rate` |
| `[` / `]` | analysis refresh interval −/+ 100 ms (100..10000 ms) |
| `c` | change connection (enter `hackrf` or ANTSDR IP/URI) |
| `u` | quickly switch to ANTSDR USB RNDIS `ip:192.168.2.1` |
| `Tab` | go to comparison of saved shapes |
| `?` | open/close the legend (live, constellation and compare) |
| `Esc` | close the legend |
| `q` | quit |

In the gain dialog (`g`): `↑/↓` selects a row, `←/→` changes it (`AMP` toggles), `d` resets defaults (`LNA 0 / VGA 0 / AMP off`; ANTSDR auto), `Enter` applies, `Esc` cancels; for ANTSDR `a` restores automatic gain. HackRF gain changes restart the IQ stream; ANTSDR changes apply live.

The analysis refresh interval is `--refresh-ms MS` (default 250, range 100..10000) and can be changed live with `[` / `]`; it controls how often the TUI decodes a new block. The SDR stream itself remains continuous — to reduce device activity/heat also lower `--rate` or `--bw`.

Capture uses `iio_readdev` (ANTSDR) or `hackrf_transfer` (HackRF); on the device the utility changes RX LO, sample rate, bandwidth and gain/gains. Before launch close SDRangel, iio-oscilloscope and other programs that may hold the SDR so they do not occupy the device.

## Constellation / Созвездие

Press `p` in live or compare view to open the constellation; `p` again returns to live.

![Constellation in Go TUI](images/constellation-go.png)

The screenshot is a real QPSK 3/5 signal at 950 MHz, 3 MS/s on the HackRF input (LNA/VGA 0 dB). Auto-detection picks QPSK; the four clusters are visible, with EVM ≈8% residual phase noise after carrier tracking. The FEC 3/5 label was selected manually with `k` (`Modcod/Модкод: QPSK 3/5`).

![Modulation selection menu in Go TUI](images/constellation-menu-go.png)

Press `m` to open this modulation menu, select with `↑/↓` and apply with `Enter` (`Esc` cancels). The `k` key opens the matching code-rate menu.

- The analyzer applies an RRC matched filter (rolloff 0.35), recovers symbol timing and carrier offset/phase, and plots up to 16k normalized I/Q symbols (RMS radius = 1) as a Braille scatter. **Quality/Качество** is a single 0..100% score from EVM (`100% × (1 − EVM/50%)`, higher is better); **EVM** is the RMS distance to the nearest ideal point (lower is better); **Rel** is the RMS phase error divided by the ideal spacing; `detect` is auto-detection confidence.
- **Automatic symbol rate** is used by default (`--symbol-rate 0`); `--symbol-rate HZ` sets it manually. If no symbol-rate line is detected (for example raw symbol samples at the sample rate), the view falls back to the raw samples.
- **Automatic modulation** (`--mod auto`, default) detects BPSK, QPSK, 8PSK, 16APSK (4+12), 32APSK (4+12+16) and CW (unmodulated carrier, carrier offset + line purity). Manual selection in TUI: press `m` to open the modulation menu, choose with `↑/↓`, confirm with `Enter` (`Esc` cancels); CLI flag `--mod bpsk|qpsk|8psk|16apsk|32apsk|cw` also works.
- **Modcod/code rate**: only modulation type can be inferred from the constellation; FEC code rate changes coding redundancy only and does not change the constellation shape (for the same modulation), so it is a manual label. Press `k` to open the code-rate selection menu (or use `--modcod qpsk-1/4`, `--modcod 8psk-3/4`). The label is shown in the `Modcod/Модкод` field.
- A clean high-SNR source should show tight clusters at the ideal angles (2/4/8 points per ring for PSK, 2/3 rings for APSK, or a single CW point). Arcs or wide smears indicate residual phase noise, low SNR, clipping or an unsuitable symbol-rate/pulse-shape setting. Very narrow or missing clusters can also be caused by LO phase noise in the source/receiver chain.
- Keys in this view: `←/→` (or `h/l`) tune by the selected step, `1/2/3` set step 1 kHz/1 MHz/10 MHz, `↑/↓` change step, `m` modulation selection menu, `k` code-rate selection menu, `[ / ]` refresh interval, `c` connection menu, `u` USB RNDIS, `?` legend, `q` quit.

### Auto-detection algorithm

Both Go and Rust versions use the same pipeline.

1. **IQ and DC**: decode raw SC16 (ANTSDR) or CS8 (HackRF) samples into complex values and subtract the DC mean.
2. **CW check** (`auto`/`cw`): Hann-windowed FFT; if the strongest bin plus ±5 neighbours contain at least 25% of total power, the signal is classified as `CW` (unmodulated carrier) and its carrier offset and line purity are shown. A carrier exactly at 0 Hz after DC removal can be lost; shift tuning by 1–2 steps.
3. **Symbol rate and timing**: the envelope-power spectrum (`|x|² − mean`, Hann-windowed FFT, parabolic peak interpolation) gives the cyclostationary line at `Rs`, rejected if the peak is below 20× the median bin power; if no line exists, raw samples are used directly. Oerder–Meyr recovers the symbol timing, then an RRC matched filter (roll-off 0.35, span 8 symbols) samples up to 16,384 symbols at their centers.
4. **Candidates**:
   - **PSK M=2/4/8**: normalize by RMS, raise to the M-th power, find residual CFO with a zero-padded FFT and adjacent-bin correlation, track phase with a 3-symbol sliding window, rotate the symbols and compare with ideal M-PSK points. A candidate is valid only when all M phase bins contain at least 1% of the evaluated symbols.
   - **16APSK (4+12) / 32APSK (4+12+16)**: estimate coarse CFO from the 4th-power tone, inner-ring phase, split amplitudes into 2/3 rings with k-means, refine CFO and phase over 3 iterations using nearest-ring phase errors, normalize by RMS and compare with the ideal rings. A candidate is valid only when all phase bins are occupied and the ring centers are separated (>1.4× between rings for 2 rings; >1.4× and >1.3× for 3 rings).
5. **Selection**: candidates are evaluated from lowest to highest order; the first valid candidate becomes the best, and a higher-order valid candidate replaces it only if `EVM < 0.70 × current EVM` (at least 30% improvement); APSK additionally requires occupied bins and separated rings. This prevents noisy or clipped QPSK from flipping to 8PSK/16APSK/32APSK. If no valid candidate exists, the lowest-EVM PSK fit is used as fallback.
6. **Metrics**: `EVM` is the RMS distance to the nearest ideal point after RMS-radius normalization (lower is better); `Quality = 100% × clamp(1 − EVM / 0.5)` (100% at EVM=0, 0% at EVM ≥ 50%); `Rel` is the RMS phase error divided by the ideal angular spacing; `detect = 100% × clamp(1 − Rel / 0.25)` is the auto-detection confidence, not signal quality. `M`, `Points`, `SPS` and `Offset` come from the winning candidate. FEC code rate is a manual label only — for the same modulation it does not change the constellation shape.

## Legend / Легенда

![Metrics and notation legend](images/legend.png)

If the metrics or icons are unclear, press `?` in either mode (live or compare) to open this legend. It also describes connection keys (`c`, `u`), changing IP/URI and switching to HackRF. Close it with `Esc` or `?` again.

- `● streaming / поток` — IQ stream from ANTSDR or HackRF is running
- `◌ waiting for IQ / ждём IQ` — waiting for data or retuning in progress
- `● STREAM ERROR / ошибка потока` — stream stopped: check the board, SDRangel, iio-oscilloscope
- `Level / Уровень` — peak spectral density (apex), dBFS/Hz
- `Power / Мощность` — signal power in Tracking BW minus noise, dBFS
- `SNR / ОСШ` — peak above the noise floor, dB
- `Noise / Шум` — noise floor estimate from band edges, dBFS/Hz
- `w-3dB..w-20dB` — spectrum width at −3 / −6 / −10 / −20 dB from the peak, MHz
- `n/a` — value not measured: level below noise or no signal
- `OBW99` — bandwidth containing 99% of signal power, MHz
- `R10` — `w-10dB / w-3dB`; grows with rolloff; `n/a` — not enough data
- `c` — connection dialog (`hackrf` or ANTSDR IP/URI); `u` — ANTSDR USB RNDIS `ip:192.168.2.1`; `--device hackrf`/`--hackrf` — start with HackRF

In the comparison table: `*` — baseline signal, row highlight — selected signal; `dLevel/dPower/dSNR` and `ΔУров./ΔМощ./ΔОСШ` — difference vs baseline, `dR/ΔR` — R10 difference, `ShapeΔ/ΔФорма` — RMS difference of normalized spectra in dB. On the chart `selected − baseline`: orange upward — wider than baseline, blue downward — narrower/lower than baseline.

## Comparing saved shapes

![Comparing two rolloffs in Go TUI](images/compare-go.png)

The screenshot compares two synthetic shapes from `docs/demo/`: baseline `rolloff_0.20.json` and selected `rolloff_0.35.json` (demo data to show the metrics working). The table and labels are in English and Russian.

- Table columns: `Level`, `Power`, `SNR`, widths `w3/w10`, `R10`, deltas vs baseline and `ShapeΔ`.
- `DIFFERENCE` panel — selected narrow/wide widths, `ΔR10` and shape difference (RMS and max).
- Bottom — chart of normalized spectrum difference `selected − baseline` in dB. Wider shoulders produce positive "humps" at the edges and a negative difference in the center.

Comparison mode controls:

| Key | Action |
|---|---|
| `↑` / `↓` | select a file |
| `Enter` or `b` | set the selected file as baseline |
| `r` | reload `*.json` from `--dir` |
| `Tab` | return to live mode |
| `?` | open/close the legend |
| `Esc` | close the legend |
| `q` | quit |

A saved file is named `shape_<centerHz>_<unix>.json`. After saving you can rename it, e.g. to `rolloff_0.20.json` and `rolloff_0.35.json` — comparison reads all `*.json` in the directory.

Interface and table headers are in English and Russian (`signal / имя`, `Level / Уровень`, `dLevel / ΔУров.`, etc.).

Command-line comparison, without the TUI:

```sh
./spectrum-go compare --dir .
./spectrum-go compare rolloff_0.20.json rolloff_0.35.json
```

## How to evaluate rolloff

![RRC spectrum shape at different rolloffs](images/rolloff-explanation.png)

For an RRC signal with symbol rate `Rs` and parameter `α`:

- the −3 dB width is close to `Rs` and depends weakly on `α`;
- the flat part of the spectrum shrinks while the −10 / −20 dB "shoulders" widen as `α` grows;
- the total width grows as `Rs · (1 + α)`.

Diagram: synthetic RRC with `Rs = 5 MHz`, `α = 0.20` and `α = 0.35`. Changing `α`:

| Metric | α = 0.20 | α = 0.35 | What it shows |
|---|---:|---:|---|
| `w−3` | 4.72 MHz | 4.51 MHz | almost unchanged |
| `w−10` | 5.23 MHz | 5.42 MHz | shoulders widen |
| `w−20` | 5.59 MHz | 6.03 MHz | widening is more visible at a low level |
| `R10 = w−10 / w−3` | 1.11 | 1.20 | convenient dimensionless rolloff indicator |
| `ShapeΔ RMS` | — | 4.22 dB | RMS difference of normalized spectra |

### Metrics in the TUI

| Metric | Meaning |
|---|---|
| `Level / Уровень` | peak spectral density in dBFS/Hz (apex level) |
| `Power / Мощность` | integrated signal power in the tracking band minus noise, dBFS |
| `SNR / ОСШ` | peak above the noise floor, dB |
| `w−3dB` … `w−20dB` | spectrum width at −N dB from the peak; `n/a` — below noise |
| `OBW99` | bandwidth containing 99% of signal power after noise subtraction |
| `R10` | `w−10dB / w−3dB`; grows with rolloff; `n/a` — no data |
| `ShapeΔ / ΔФорма` | RMS difference of normalized spectra aligned by signal center; independent of overall level/gain |
| `ShapeΔ max` | maximum shape difference in dB (in the `DIFFERENCE` panel) |

`Level`, `Power` and `SNR` depend on gain and reception conditions — comparing them between series makes sense only at the same gain. For verifying rolloff specifically, the main indicators are `R10`, widths `w−10`/`w−20`/`OBW99` and `ShapeΔ`.

### Experiment procedure

1. Close SDRangel/iio-oscilloscope. Start the TUI with the required carrier, sample rate and bandwidth:

   ```sh
   ./spectrum-go --freq 950e6 --rate 20e6 --bw 20e6 --gain 20
   ```

   Tracking bandwidth must be wider than the signal; ANTSDR analog bandwidth should have margin so its filter does not cut the shoulders. Make sure the ADC is not overloaded.

2. Set the first rolloff on the modem and wait for synchronization. When the spectrum settles, press `s` — the shape is saved.

3. Change the rolloff on the modem, wait for resynchronization, and press `s` again. A second file is produced.

4. Press `Tab`, select the second file (`↑/↓`), leaving the first as baseline (`Enter`/`b`). Compare `w−10`, `w−20`, `R10`, `ΔR10` and the `ShapeΔ` chart.

5. With the same `Rs`, growth of `R10` and widening shoulders mean the rolloff really changed. If all metrics match, check that the new rolloff was applied to TX/modulator, that the modem restarted modulation, and that ANTSDR bandwidth does not limit the signal.

## Build

Static builds for Linux amd64, Linux arm64 and Windows amd64:

```sh
make build-all VERSION=0.1.0
# outputs: spectrum-go, spectrum-go-arm64, spectrum-go.exe
```

`make build`, `make build-linux-arm64`, `make build-windows`, `make test`, `make fmt`, `make clean` are also available. `--version` prints the build version. Pushing a tag `v*` runs `.github/workflows/release.yml` and publishes static binaries in a GitHub Release.

Requires `iio_attr` and `iio_readdev` from libiio; on Linux they are already installed in the system. `hackrf_info` and `hackrf_transfer` come from the `hackrf` / `hackrf-tools` package.
