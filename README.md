[English](README.md) | [Русский](README.ru.md)

# ANTSDR / HackRF spectrum and rolloff TUI (Go)

Terminal spectrum analyzer for **ANTSDR E310** (libiio over IP/USB) and **HackRF One** (USB). Shows a live spectrum, saves signal shapes to JSON, compares several saved shapes to evaluate rolloff, and displays an I/Q constellation with manual BPSK/QPSK/8PSK/16APSK/32APSK/CW selection, mismatch hint, SNR and a 0–100% quality score. Interface labels and legend are bilingual (English/Russian).

## Requirements

- Go 1.24+
- `iio_attr` and `iio_readdev` from libiio (for ANTSDR)
- `hackrf_info` and `hackrf_transfer` from `hackrf` / `hackrf-tools` (for HackRF)

## Build

```sh
CGO_ENABLED=0 go build -trimpath -ldflags '-s -w -buildid=' -o spectrum-go .
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags '-s -w -buildid=' -o spectrum-go.exe .
```

Or use the Makefile: `make build` (Linux), `make build-windows` (Windows), `make test`, `make fmt`, `make clean`.

## Run

```sh
./spectrum-go                      # auto-detect HackRF, fall back to ANTSDR ip:192.168.1.10
./spectrum-go --freq 950e6 --gain 20
./spectrum-go --hackrf --rate 10e6 --freq 950e6 --lna 0 --vga 0
./spectrum-go --mod 8psk --symbol-rate 0      # manual modulation (default qpsk); press p for constellation
./spectrum-go --refresh-ms 250             # analysis refresh interval 100..10000 ms ([ / ] in TUI)
./spectrum-go --modcod qpsk-1/4            # manual modulation + code-rate label
./spectrum-go compare --dir .      # compare saved *.json shapes
```

Without connection flags the utility checks for HackRF via `hackrf_info`, then tries ANTSDR `ip:192.168.1.10`; on failure it opens the connection menu.

## Keys

| Key | Action |
|---|---|
| `←` / `→`, `h` / `l` | tune RX LO by the selected step |
| `1` / `2` / `3` | tuning step 1 kHz / 1 MHz / 10 MHz |
| `↑` / `↓` | change step (live) or select shape (compare) |
| `-` / `+` | tracking bandwidth −/+ 1 MHz |
| `s` | save signal shape |
| `p` | constellation view (Braille I/Q scatter, Quality %, EVM, SNR, manual modulation and mismatch hint) |
| `m` / `k` | modulation menu (`BPSK/QPSK/8PSK/16APSK/32APSK/CW`) / FEC code-rate label menu |
| `[` / `]` | analysis refresh interval −/+ 100 ms (100..10000 ms) |
| `c` / `u` | connection menu / ANTSDR USB RNDIS `ip:192.168.2.1` |
| `Tab` | switch live / compare |
| `Enter` / `b` | set selected shape as baseline (compare) |
| `r` | reload shapes (compare) |
| `?` / `Esc` | open-close legend / close |
| `q` | quit |

Constellation view uses automatic symbol-rate and timing recovery by default; pass `--symbol-rate HZ` to set it manually. Modulation is selected manually (`m` or `--mod`, default QPSK): BPSK, QPSK, 8PSK, 16APSK, 32APSK and CW. If another modulation fits much better, a colored blinking **Hint/Подсказка** suggests it and the quality score is lowered. **Quality/Качество** is derived from EVM (`100% × (1 − EVM/50%)`, higher is better); **EVM** is the distance to the nearest ideal point (lower is better); **SNR/ОСШ** is `−20·log10(EVM)` dB, shown next to EVM. Code rate (FEC) changes only redundancy and never changes the constellation shape, so it is a manual label (`k` or `--modcod qpsk-1/4`).

## Test

```sh
go test ./...
```

## Documentation

- [docs/TUI.md](docs/TUI.md) — full guide (English)
- [docs/TUI.ru.md](docs/TUI.ru.md) — полное руководство (русский)
