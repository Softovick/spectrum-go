[English](README.md) | [Русский](README.ru.md)

# ANTSDR / HackRF spectrum and rolloff TUI (Go)

Terminal spectrum analyzer for **ANTSDR E310** (libiio over IP/USB) and **HackRF One** (USB). Shows a live spectrum, saves signal shapes to JSON, compares several saved shapes to evaluate rolloff, and displays a PSK I/Q constellation with automatic BPSK/QPSK/8PSK detection. Interface labels and legend are bilingual (English/Russian).

## Requirements

- Go 1.24+
- `iio_attr` and `iio_readdev` from libiio (for ANTSDR)
- `hackrf_info` and `hackrf_transfer` from `hackrf` / `hackrf-tools` (for HackRF)

## Build

```sh
CGO_ENABLED=0 go build -trimpath -ldflags '-s -w -buildid=' -o antsdr-tui .
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags '-s -w -buildid=' -o antsdr-tui.exe .
```

## Run

```sh
./antsdr-tui                      # auto-detect HackRF, fall back to ANTSDR ip:192.168.1.10
./antsdr-tui --freq 950e6 --gain 20
./antsdr-tui --hackrf --rate 10e6 --freq 950e6 --lna 0 --vga 0
./antsdr-tui --mod auto --symbol-rate 0   # PSK auto-detect; press p for constellation
./antsdr-tui --modcod qpsk-1/4            # manual modulation + code-rate label
./antsdr-tui compare --dir .      # compare saved *.json shapes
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
| `p` | PSK constellation view (Braille I/Q scatter, EVM, order/confidence) |
| `m` / `k` | open modulation selection menu (`AUTO/QPSK/8PSK/BPSK`) / code-rate menu |
| `c` / `u` | connection menu / ANTSDR USB RNDIS `ip:192.168.2.1` |
| `Tab` | switch live / compare |
| `Enter` / `b` | set selected shape as baseline (compare) |
| `r` | reload shapes (compare) |
| `?` / `Esc` | open-close legend / close |
| `q` | quit |

Constellation view uses automatic symbol-rate and timing recovery by default; pass `--symbol-rate HZ` to set it manually. Automatic detection covers BPSK, QPSK and 8PSK. Code rate (FEC) cannot be derived from the constellation alone, so it is a manual label (`k` or `--modcod qpsk-1/4`).

## Test

```sh
go test ./...
```

## Documentation

- [docs/TUI.md](docs/TUI.md) — full guide (English)
- [docs/TUI.ru.md](docs/TUI.ru.md) — полное руководство (русский)
