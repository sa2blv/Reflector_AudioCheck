# GeuReflector AudioCheck – Client (Go)

**English** | [Deutsch](README.de.md)

AudioCheck for talk group 9998 as a **standalone client**.
The GeuReflector is **not** patched or rebuilt.

The client logs in to the reflector like a normal SvxLink node (protocol
V2, user/password from `[USERS]`/`[PASSWORDS]`), selects TG 9998, receives
the audio of every talker, measures it and serves the results to the web
pages.

```
 SvxLink node ──► GeuReflector (unchanged) ──► audiocheck-client ──► HTTP :8098
  (TG 9998)         TCP/UDP 5300                  (TG 9998)          audiocheck_simple.html
                                                                     audiocheck.html
```

## Features

- Level measurement on TG 9998: RMS, peak (dBFS), clipping
- **Audio spectrum** (80 Hz – 8 kHz, 48 bands) on both web pages
- **Mains hum detection** (50 or 60 Hz) including harmonics up to 1 kHz;
  detected hum frequencies are marked red in the spectrum
- **Listen in the browser**: the "Listen" button plays the TG audio live
  (including the echo playback)
- AGC calculation with the same control loop as before (target,
  attack/release, noise gate, peak limit); shows output level and gain
- Same HTTP interface as the patched version
  (`/audiocheck.json`, `/audiocheck/agc/on|off`, `/audiocheck/agc/target?dbfs=`)
- Both web pages are built into the program; `audiocheck_simple.html` is
  the start page
- Optional **echo mode**: after PTT release the transmission is played
  back – the original with AGC off, the processed signal with AGC on. You
  hear yourself and can adjust the microphone.
- Automatic reconnect when the reflector restarts
- Runs as a systemd service

### Difference to the patched version

As a client, AudioCheck cannot change the audio that *other* nodes hear on
TG 9998 – the reflector distributes the original. AGC therefore affects
the displayed values and the echo, not the live forwarding.

## Requirements

- Go ≥ 1.21
- libopus (development files) and pkg-config

```sh
sudo apt install golang-go libopus-dev pkg-config
```

Also runs on a Raspberry Pi (arm64/armhf). If `go version` shows a version
older than 1.21, install a newer Go from <https://go.dev/dl/>.

## Configure the reflector

Add one user to the `svxreflector.conf` of the GeuReflector:

```ini
[USERS]
OE9SAU-AC=audiocheck

[PASSWORDS]
audiocheck="a-long-secret-password"
```

The callsign must match `ACCEPT_CALLSIGN`. With the default setting e.g.
`OE9SAU-AC` is valid (suffix max. 3 characters), `AUDIOCHECK` is not.

**Keep TG 9998 local.** Without the patch the reflector treats TG 9998
like any other TG. To keep it off the trunks, add to every trunk section:

```ini
[TRUNK_AB]
...
BLACKLIST_TGS=9998
```

Satellites forward all TGs by default. To keep TG 9998 away from a
satellite, set a `SATELLITE_FILTER` on the satellite that excludes 9998,
e.g. `SATELLITE_FILTER=1-9997,9999-999999999`.

Then restart the reflector.

## Configuration

All settings are stored in a config file in INI format (same style as
`svxreflector.conf`). Template with explanations:
[`deploy/audiocheck-client.conf`](deploy/audiocheck-client.conf).

```ini
[REFLECTOR]
HOST=127.0.0.1
PORT=5300
CALLSIGN=OE9SAU-AC
AUTH_KEY="a-long-secret-password"
TG=9998

[HTTP]
LISTEN=127.0.0.1:8098
READONLY=0
STREAM=1

[AGC]
ENABLED=0
TARGET_DBFS=-12

[HUM]
MAINS_HZ=50

[ECHO]
ENABLED=1
DELAY=1s
MAX_LENGTH=60s
```

The file is read from `/etc/audiocheck-client/audiocheck-client.conf` or
from the path given with `-config /path/file.conf`. Unknown keys and
invalid values are reported at startup with the line number. Put values
containing `#` or `;` (e.g. passwords) in double quotes.

Order (later wins): built-in defaults → config file → environment
variables (`AUDIOCHECK_*`) → command line. `audiocheck-client -h` lists
all options with section, key and environment variable.

| Section / key            | Default          | Meaning |
|--------------------------|------------------|---------|
| `[REFLECTOR] HOST`       | `127.0.0.1`      | Reflector address |
| `[REFLECTOR] PORT`       | `5300`           | Reflector port (TCP and UDP) |
| `[REFLECTOR] CALLSIGN`   | –                | User from `[USERS]` (required) |
| `[REFLECTOR] AUTH_KEY`   | –                | Password from `[PASSWORDS]` (required) |
| `[REFLECTOR] TG`         | `9998`           | AudioCheck talk group |
| `[REFLECTOR] NODE_LOCATION`, `SYSOP` | `AudioCheck` | Shown on the reflector status page |
| `[HTTP] LISTEN`          | `127.0.0.1:8098` | Web server address (`0.0.0.0:8098` = all interfaces) |
| `[HTTP] WEB_DIR`         | built in         | Serve your own HTML files from this directory |
| `[HTTP] READONLY`        | `0`              | Disable AGC control via HTTP |
| `[HTTP] STREAM`          | `1`              | Allow listening in the browser |
| `[HTTP] MAX_LISTENERS`   | `10`             | Maximum number of simultaneous listeners |
| `[AGC] ENABLED`          | `0`              | AGC on at startup |
| `[AGC] TARGET_DBFS`      | `-12`            | AGC target level (-36 … -6 dBFS) |
| `[HUM] MAINS_HZ`         | `50`             | Mains frequency: 50, 60 or 0 (off) |
| `[HUM] HARMONICS`        | `20`             | Number of harmonics checked (up to 1 kHz) |
| `[ECHO] ENABLED`         | `0`              | Echo mode |
| `[ECHO] DELAY`           | `1s`             | Pause before playback |
| `[ECHO] MAX_LENGTH`      | `60s`            | Maximum recording length |

## Build and run

```sh
cd audiocheck-client
cp deploy/audiocheck-client.conf my.conf
nano my.conf                              # enter callsign and password

go run . -config my.conf                  # run directly
# or build a binary:
go build -o audiocheck-client .
./audiocheck-client -config my.conf
```

Use `go run .` – not `go run main.go`, the program consists of several
files.

Web pages: `http://127.0.0.1:8098/` (simple display, start page) and
`http://127.0.0.1:8098/audiocheck.html` (with AGC control).

## Install as a service

```sh
go build -o audiocheck-client .
sudo useradd --system --no-create-home --shell /usr/sbin/nologin audiocheck
sudo install -m 755 audiocheck-client /usr/local/bin/
sudo install -d /etc/audiocheck-client
sudo install -m 640 -o root -g audiocheck deploy/audiocheck-client.conf /etc/audiocheck-client/
sudo nano /etc/audiocheck-client/audiocheck-client.conf   # enter callsign and password
sudo install -m 644 deploy/audiocheck-client.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now audiocheck-client
journalctl -u audiocheck-client -f
```

The config file contains the password: `640 root:audiocheck` makes it
readable for the service only.

| Task | Command |
|------|---------|
| Status | `systemctl status audiocheck-client` |
| Log | `journalctl -u audiocheck-client -f` |
| After config changes | `sudo systemctl restart audiocheck-client` |
| Stop | `sudo systemctl stop audiocheck-client` |
| Disable autostart | `sudo systemctl disable audiocheck-client` |

**Update:** rebuild, `sudo install -m 755 audiocheck-client /usr/local/bin/`,
then `sudo systemctl restart audiocheck-client`.

## Web server / access control

By default the client listens on `127.0.0.1` only. For access from
outside, either set `LISTEN=0.0.0.0:8098` (and open port 8098 in the
firewall) or use an existing nginx in front of it. Protect the AGC
control (or set `READONLY=1`):

```nginx
location = /audiocheck.json      { proxy_pass http://127.0.0.1:8098; }
location /audiocheck/agc/        { proxy_pass http://127.0.0.1:8098;
                                   auth_basic "AudioCheck";
                                   auth_basic_user_file /etc/nginx/audiocheck.htpasswd; }
location ~ ^/audiocheck(_simple)?\.html$ { proxy_pass http://127.0.0.1:8098; }
location ~ ^/audiocheck-extra\.(js|css)$ { proxy_pass http://127.0.0.1:8098; }
location = /audiocheck/stream    { proxy_pass http://127.0.0.1:8098;
                                   proxy_buffering off;
                                   proxy_read_timeout 1h; }
```

Without `proxy_buffering off` the browser audio stutters.

## HTTP interface

| Path | Method | Content |
|------|--------|---------|
| `/` | GET | Redirect to `audiocheck_simple.html` |
| `/audiocheck.json` (also `/audiocheck`) | GET | Current values |
| `/audiocheck/agc/on`, `/audiocheck/agc/off` | POST | Switch AGC |
| `/audiocheck/agc/target?dbfs=-12` | POST | Set AGC target level |
| `/audiocheck/stream` | GET | Live audio |

Besides the level values, `/audiocheck.json` contains the connection
status under `reflector`, `echo_enabled` / `echo_playing`, the spectrum
(`spectrum`, dBFS per band, centre frequencies in `spectrum_hz`), the hum
detection (`hum`) and `stream_enabled` / `listeners`.

`/audiocheck/stream` delivers the audio as an endless HTTP stream: PCM,
16 kHz, mono, 16 bit little endian. Test e.g.:

```sh
curl -sN http://127.0.0.1:8098/audiocheck/stream | aplay -f S16_LE -r 16000 -c 1
```

## Mains hum detection

Hum from the mains shows up as narrow, steady tones at multiples of the
mains frequency (100, 150, 200 Hz … for 50 Hz). Speech has harmonics as
well, but its pitch changes all the time. The client therefore analyses
the last second (Goertzel filters, about 1 Hz resolution) and compares
every harmonic with the level a few Hz beside it.

- Most reliable: press PTT for 2–3 seconds **without speaking**.
- The OPUS codec usually filters out a 50 Hz fundamental; 100/150/200 Hz
  remain.
- A test tone that happens to be a multiple of the mains frequency
  (e.g. 1000 Hz) is recognised as a test tone and not reported as hum.

## Testing without a radio

`cmd/testtalker` logs in as a second node, sends a 1 kHz tone with a known
level and measures an echo coming back. `-hum` adds hum (100/150/250 Hz),
`-tone=false` sends hum only:

```sh
go run ./cmd/testtalker -host 127.0.0.1 -callsign OE9TST -auth-key xxx -level -20
go run ./cmd/testtalker -host 127.0.0.1 -callsign OE9TST -auth-key xxx -tone=false -hum -50
```

(Add a second user to `[USERS]` for this.)

## Troubleshooting

| Message | Cause |
|---------|-------|
| `reflector error: Invalid callsign` | Callsign does not match `ACCEPT_CALLSIGN` of the reflector |
| `reflector error: Access denied` | Wrong password, or the callsign is already logged in |
| `Package opus was not found` | `libopus-dev` or `pkg-config` missing |
| `undefined: loadConfig` | Started with `go run main.go` – use `go run .` |
| Web page not reachable from another PC | `LISTEN` is `127.0.0.1`, or port 8098 blocked by the firewall |

## Credits

**AudioCheck by OE9SAU** – December 2026

Project: <https://github.com/OE9SAU/SVXLink_Git/tree/main/GeuReflector_AudioCheck>

Based on [GeuReflector](https://github.com/audric/GeuReflector) and the
SvxLink reflector protocol by Tobias Blomberg, SM0SVX.
