# GeuReflector AudioCheck – Client (Go)

[English](README.md) | **Deutsch**

AudioCheck für Talkgroup 9998 als **eigenständiger Client**.
Der GeuReflector wird **nicht** gepatcht oder neu kompiliert.

Der Client meldet sich wie eine normale SvxLink-Node am Reflektor an
(Protokoll V2, Benutzer/Passwort aus `[USERS]`/`[PASSWORDS]`), wählt
TG 9998, empfängt das Audio jedes Talkers, misst es und stellt die
Ergebnisse für die Webseiten bereit.

```
 SvxLink-Node ──► GeuReflector (unverändert) ──► audiocheck-client ──► HTTP :8098
  (TG 9998)          TCP/UDP 5300                   (TG 9998)          audiocheck_simple.html
                                                                       audiocheck.html
```

## Funktionen

- Pegelmessung auf TG 9998: RMS, Peak (dBFS), Clipping
- **Audiospektrum** (80 Hz – 8 kHz, 48 Bänder) auf beiden Webseiten
- **Netzbrumm-Erkennung** (50 oder 60 Hz) mit Obertönen bis 1 kHz;
  erkannte Brummfrequenzen werden im Spektrum rot markiert
- **Mithören im Browser**: Die Schaltfläche „Listen“ spielt das Audio der
  TG live ab (inkl. Echo-Wiedergabe)
- AGC-Berechnung mit derselben Regelung wie bisher (Ziel, Attack/Release,
  Noise-Gate, Peak-Limit); Anzeige von Ausgangspegel und Verstärkung
- Gleiche HTTP-Schnittstelle wie die gepatchte Version
  (`/audiocheck.json`, `/audiocheck/agc/on|off`, `/audiocheck/agc/target?dbfs=`)
- Beide Webseiten sind im Programm eingebaut; `audiocheck_simple.html` ist
  die Startseite
- Optionaler **Echo-Modus**: Nach dem Loslassen der PTT wird die Aussendung
  wieder abgespielt – bei AGC AUS das Original, bei AGC EIN das bearbeitete
  Signal. So hört man sich selbst und kann das Mikrofon einstellen.
- Automatischer Neuaufbau der Verbindung, wenn der Reflektor neu startet
- Betrieb als systemd-Dienst

### Unterschied zur gepatchten Version

Als Client kann AudioCheck das Audio, das *andere* Nodes auf TG 9998
hören, nicht verändern – der Reflektor verteilt das Original. Die AGC
wirkt daher auf die Messanzeige und auf das Echo, nicht auf die
Live-Weiterleitung.

## Voraussetzungen

- Go ≥ 1.21
- libopus (Entwicklungsdateien) und pkg-config

```sh
sudo apt install golang-go libopus-dev pkg-config
```

Läuft auch auf einem Raspberry Pi (arm64/armhf). Zeigt `go version` eine
ältere Version als 1.21, eine neuere Go-Version von <https://go.dev/dl/>
installieren.

## Reflektor konfigurieren

In der `svxreflector.conf` des GeuReflectors einen Benutzer anlegen:

```ini
[USERS]
OE9SAU-AC=audiocheck

[PASSWORDS]
audiocheck="ein-langes-geheimes-passwort"
```

Das Rufzeichen muss zu `ACCEPT_CALLSIGN` passen. Mit der
Standardeinstellung ist z. B. `OE9SAU-AC` gültig (Suffix max. 3 Zeichen),
`AUDIOCHECK` dagegen nicht.

**TG 9998 lokal halten.** Ohne Patch behandelt der Reflektor TG 9998 wie
jede andere TG. Damit sie nicht über Trunks läuft, in jedem
Trunk-Abschnitt ergänzen:

```ini
[TRUNK_AB]
...
BLACKLIST_TGS=9998
```

Satelliten leiten standardmäßig alle TGs weiter. Soll TG 9998 dort nicht
erscheinen, auf dem Satelliten einen `SATELLITE_FILTER` setzen, der 9998
ausschließt, z. B. `SATELLITE_FILTER=1-9997,9999-999999999`.

Danach den Reflektor neu starten.

## Konfiguration

Alle Einstellungen stehen in einer Konfigurationsdatei im INI-Format
(gleicher Stil wie `svxreflector.conf`). Vorlage mit Erklärungen:
[`deploy/audiocheck-client.conf`](deploy/audiocheck-client.conf).

```ini
[REFLECTOR]
HOST=127.0.0.1
PORT=5300
CALLSIGN=OE9SAU-AC
AUTH_KEY="ein-langes-geheimes-passwort"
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

Die Datei wird unter `/etc/audiocheck-client/audiocheck-client.conf`
gesucht oder mit `-config /pfad/datei.conf` angegeben. Unbekannte
Schlüssel und ungültige Werte werden beim Start mit Zeilennummer
gemeldet. Werte mit `#` oder `;` (z. B. Passwörter) in doppelte
Anführungszeichen setzen.

Reihenfolge (später gewinnt): eingebaute Standardwerte →
Konfigurationsdatei → Umgebungsvariablen (`AUDIOCHECK_*`) →
Kommandozeile. `audiocheck-client -h` zeigt alle Optionen mit Abschnitt,
Schlüssel und Umgebungsvariable.

| Abschnitt / Schlüssel    | Standard         | Bedeutung |
|--------------------------|------------------|-----------|
| `[REFLECTOR] HOST`       | `127.0.0.1`      | Reflektor-Adresse |
| `[REFLECTOR] PORT`       | `5300`           | Reflektor-Port (TCP und UDP) |
| `[REFLECTOR] CALLSIGN`   | –                | Benutzer aus `[USERS]` (Pflicht) |
| `[REFLECTOR] AUTH_KEY`   | –                | Passwort aus `[PASSWORDS]` (Pflicht) |
| `[REFLECTOR] TG`         | `9998`           | AudioCheck-Talkgroup |
| `[REFLECTOR] NODE_LOCATION`, `SYSOP` | `AudioCheck` | Anzeige auf der Statusseite des Reflektors |
| `[HTTP] LISTEN`          | `127.0.0.1:8098` | Adresse des Webservers (`0.0.0.0:8098` = alle Schnittstellen) |
| `[HTTP] WEB_DIR`         | eingebaut        | Eigene HTML-Dateien aus diesem Verzeichnis liefern |
| `[HTTP] READONLY`        | `0`              | AGC-Steuerung per HTTP sperren |
| `[HTTP] STREAM`          | `1`              | Mithören im Browser erlauben |
| `[HTTP] MAX_LISTENERS`   | `10`             | Maximale Anzahl gleichzeitiger Hörer |
| `[AGC] ENABLED`          | `0`              | AGC beim Start einschalten |
| `[AGC] TARGET_DBFS`      | `-12`            | AGC-Zielpegel (-36 … -6 dBFS) |
| `[HUM] MAINS_HZ`         | `50`             | Netzfrequenz: 50, 60 oder 0 (aus) |
| `[HUM] HARMONICS`        | `20`             | Anzahl geprüfter Obertöne (bis 1 kHz) |
| `[ECHO] ENABLED`         | `0`              | Echo-Modus |
| `[ECHO] DELAY`           | `1s`             | Pause vor der Wiedergabe |
| `[ECHO] MAX_LENGTH`      | `60s`            | Maximale Aufnahmedauer |

## Kompilieren und starten

```sh
cd audiocheck-client
cp deploy/audiocheck-client.conf my.conf
nano my.conf                              # Rufzeichen und Passwort eintragen

go run . -config my.conf                  # direkt starten
# oder ein Programm erzeugen:
go build -o audiocheck-client .
./audiocheck-client -config my.conf
```

`go run .` verwenden – nicht `go run main.go`, das Programm besteht aus
mehreren Dateien.

Webseiten: `http://127.0.0.1:8098/` (einfache Anzeige, Startseite) und
`http://127.0.0.1:8098/audiocheck.html` (mit AGC-Steuerung).

## Installation als Dienst

```sh
go build -o audiocheck-client .
sudo useradd --system --no-create-home --shell /usr/sbin/nologin audiocheck
sudo install -m 755 audiocheck-client /usr/local/bin/
sudo install -d /etc/audiocheck-client
sudo install -m 640 -o root -g audiocheck deploy/audiocheck-client.conf /etc/audiocheck-client/
sudo nano /etc/audiocheck-client/audiocheck-client.conf   # Rufzeichen und Passwort eintragen
sudo install -m 644 deploy/audiocheck-client.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now audiocheck-client
journalctl -u audiocheck-client -f
```

Die Konfigurationsdatei enthält das Passwort: Mit `640 root:audiocheck`
kann nur der Dienst sie lesen.

| Aufgabe | Befehl |
|---------|--------|
| Status | `systemctl status audiocheck-client` |
| Log | `journalctl -u audiocheck-client -f` |
| Nach Änderungen der Konfiguration | `sudo systemctl restart audiocheck-client` |
| Stoppen | `sudo systemctl stop audiocheck-client` |
| Autostart abschalten | `sudo systemctl disable audiocheck-client` |

**Aktualisieren:** neu kompilieren,
`sudo install -m 755 audiocheck-client /usr/local/bin/`, danach
`sudo systemctl restart audiocheck-client`.

## Webserver / Zugriffsschutz

Der Client lauscht standardmäßig nur auf `127.0.0.1`. Für den Zugriff von
außen entweder `LISTEN=0.0.0.0:8098` setzen (und Port 8098 in der Firewall
öffnen) oder über einen bestehenden nginx weiterleiten. Die AGC-Steuerung
schützen (oder `READONLY=1` setzen):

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

Ohne `proxy_buffering off` stockt das Audio im Browser.

## HTTP-Schnittstelle

| Pfad | Methode | Inhalt |
|------|---------|--------|
| `/` | GET | Weiterleitung auf `audiocheck_simple.html` |
| `/audiocheck.json` (auch `/audiocheck`) | GET | Aktuelle Messwerte |
| `/audiocheck/agc/on`, `/audiocheck/agc/off` | POST | AGC ein-/ausschalten |
| `/audiocheck/agc/target?dbfs=-12` | POST | AGC-Zielpegel setzen |
| `/audiocheck/stream` | GET | Live-Audio |

`/audiocheck.json` enthält neben den Pegelwerten den Verbindungsstatus
unter `reflector`, `echo_enabled` / `echo_playing`, das Spektrum
(`spectrum`, dBFS je Band, Mittenfrequenzen in `spectrum_hz`), die
Brumm-Erkennung (`hum`) sowie `stream_enabled` / `listeners`.

`/audiocheck/stream` liefert das Audio als endlosen HTTP-Datenstrom: PCM,
16 kHz, mono, 16 Bit little endian. Zum Test z. B.:

```sh
curl -sN http://127.0.0.1:8098/audiocheck/stream | aplay -f S16_LE -r 16000 -c 1
```

## Netzbrumm-Erkennung

Brumm aus dem Netz erscheint als schmale, gleichbleibende Töne bei
Vielfachen der Netzfrequenz (100, 150, 200 Hz … bei 50 Hz). Sprache hat
ebenfalls Obertöne, ihre Tonhöhe ändert sich aber ständig. Der Client
analysiert deshalb jeweils die letzte Sekunde (Goertzel-Filter, ca. 1 Hz
Auflösung) und vergleicht jeden Oberton mit dem Pegel wenige Hz daneben.

- Am zuverlässigsten: PTT 2–3 Sekunden drücken, **ohne zu sprechen**.
- Ein 50-Hz-Grundton wird vom OPUS-Codec meist weggefiltert;
  100/150/200 Hz bleiben erhalten.
- Ein Testton, der zufällig ein Vielfaches der Netzfrequenz ist
  (z. B. 1000 Hz), wird als Testton erkannt und nicht als Brumm gemeldet.

## Testen ohne Funkgerät

`cmd/testtalker` meldet sich als zweite Node an, sendet einen 1-kHz-Ton
mit bekanntem Pegel und misst ein zurückkommendes Echo. Mit `-hum` wird
Brumm (100/150/250 Hz) beigemischt, mit `-tone=false` nur Brumm gesendet:

```sh
go run ./cmd/testtalker -host 127.0.0.1 -callsign OE9TST -auth-key xxx -level -20
go run ./cmd/testtalker -host 127.0.0.1 -callsign OE9TST -auth-key xxx -tone=false -hum -50
```

(Dafür einen zweiten Benutzer in `[USERS]` anlegen.)

## Fehlersuche

| Meldung | Ursache |
|---------|---------|
| `reflector error: Invalid callsign` | Rufzeichen passt nicht zu `ACCEPT_CALLSIGN` des Reflektors |
| `reflector error: Access denied` | Falsches Passwort oder Rufzeichen bereits angemeldet |
| `Package opus was not found` | `libopus-dev` oder `pkg-config` fehlt |
| `undefined: loadConfig` | Mit `go run main.go` gestartet – `go run .` verwenden |
| Webseite von einem anderen PC nicht erreichbar | `LISTEN` ist `127.0.0.1` oder Port 8098 in der Firewall gesperrt |

## Credits

**AudioCheck by OE9SAU** – Dezember 2026

Projekt: <https://github.com/OE9SAU/SVXLink_Git/tree/main/GeuReflector_AudioCheck>

Basiert auf [GeuReflector](https://github.com/audric/GeuReflector) und dem
SvxLink-Reflektorprotokoll von Tobias Blomberg, SM0SVX.
