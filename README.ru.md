[English](README.md) | [Русский](README.ru.md)

# ANTSDR / HackRF — TUI для спектра и сравнения rolloff (Go)

Терминальный анализатор спектра для **ANTSDR E310** (libiio по IP/USB) и **HackRF One** (USB). Показывает живой спектр, сохраняет форму сигнала в JSON, сравнивает несколько сохранённых форм для оценки rolloff и строит созвездие PSK I/Q с автоопределением BPSK/QPSK/8PSK. Подписи интерфейса и легенда двуязычные (английский/русский).

## Требования

- Go 1.24+
- `iio_attr` и `iio_readdev` из libiio (для ANTSDR)
- `hackrf_info` и `hackrf_transfer` из `hackrf` / `hackrf-tools` (для HackRF)

## Сборка

```sh
CGO_ENABLED=0 go build -trimpath -ldflags '-s -w -buildid=' -o antsdr-tui .
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags '-s -w -buildid=' -o antsdr-tui.exe .
```

## Запуск

```sh
./antsdr-tui                      # автоопределение HackRF, иначе ANTSDR ip:192.168.1.10
./antsdr-tui --freq 950e6 --gain 20
./antsdr-tui --hackrf --rate 10e6 --freq 950e6 --lna 0 --vga 0
./antsdr-tui --mod auto --symbol-rate 0   # PSK автоопределение; p — созвездие
./antsdr-tui --modcod qpsk-1/4            # ручной modcod (модуляция + код-рейт)
./antsdr-tui compare --dir .      # сравнить сохранённые *.json
```

Без флагов подключения утилита проверяет HackRF через `hackrf_info`, затем пробует ANTSDR `ip:192.168.1.10`; при ошибке открывается меню подключения.

## Клавиши

| Клавиша | Действие |
|---|---|
| `←` / `→`, `h` / `l` | перестроить RX LO на выбранный шаг |
| `1` / `2` / `3` | шаг перестройки 1 кГц / 1 МГц / 10 МГц |
| `↑` / `↓` | сменить шаг (live) или выбрать форму (compare) |
| `-` / `+` | полоса отслеживания −/+ 1 МГц |
| `s` | сохранить форму сигнала |
| `p` | созвездие PSK (I/Q Braille-график, EVM, порядок/уверенность) |
| `m` / `k` | меню выбора модуляции (`AUTO/QPSK/8PSK/BPSK`) / меню код-рейта FEC |
| `c` / `u` | меню подключения / ANTSDR USB RNDIS `ip:192.168.2.1` |
| `Tab` | переключить live / compare |
| `Enter` / `b` | назначить выбранную форму базовой (compare) |
| `r` | перечитать формы (compare) |
| `?` / `Esc` | открыть-закрыть легенду / закрыть |
| `q` | выход |

В созвездии символьная скорость и тактирование определяются автоматически; `--symbol-rate HZ` задаёт скорость вручную. Автоопределение поддерживает BPSK, QPSK и 8PSK. Код-рейт (FEC) по одному созвездию не определяется — это ручная метка (`k` или `--modcod qpsk-1/4`).

## Тесты

```sh
go test ./...
```

## Документация

- [docs/TUI.md](docs/TUI.md) — full guide (English)
- [docs/TUI.ru.md](docs/TUI.ru.md) — полное руководство (русский)
