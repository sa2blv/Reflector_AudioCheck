// audiocheck-client: AudioCheck for GeuReflector/SvxReflector, running as a
// standalone client. The reflector does NOT need to be patched.
//
// The client logs in to the reflector like a normal SvxLink node, selects
// the AudioCheck talk group (default 9998), measures the received audio
// (RMS/peak/clipping/AGC) and serves the values at /audiocheck.json for
// the web pages.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/OE9SAU/SVXLink_Git/GeuReflector_AudioCheck/audiocheck-client/internal/audiocheck"
	"github.com/OE9SAU/SVXLink_Git/GeuReflector_AudioCheck/audiocheck-client/internal/reflector"
)

var version = "1.2.0"

// app connects reflector events with the level meter and the echo.
type app struct {
	ownCallsign string
	tg          uint32
	check       *audiocheck.AudioCheck
	echo        *Echo        // nil = echo mode disabled
	stream      *Broadcaster // nil = web audio stream disabled

	mu       sync.Mutex
	lastStop time.Time
}

func (a *app) OnConnected(nodes []string) {
	a.check.Stop()
	if a.echo != nil {
		a.echo.Abort()
	}
}

func (a *app) OnDisconnected(err error) {
	a.check.Stop()
	if a.echo != nil {
		a.echo.Abort()
	}
}

func (a *app) OnTalkerStart(tg uint32, callsign string) {
	// Ignore other talk groups and our own echo transmissions.
	if tg != a.tg || strings.EqualFold(callsign, a.ownCallsign) {
		return
	}
	log.Printf("TG %d: talker start %s", tg, callsign)
	if a.check.Active() && a.check.Snapshot().Callsign == "" {
		// Audio arrived before the TalkerStart message; just add the callsign.
		a.check.SetCallsign(callsign)
		if a.echo != nil {
			a.echo.SetCallsign(callsign)
		}
		return
	}
	a.check.Start(callsign)
	if a.echo != nil {
		a.echo.Begin(callsign)
	}
}

func (a *app) OnTalkerStop(tg uint32, callsign string) {
	if tg != a.tg || strings.EqualFold(callsign, a.ownCallsign) {
		return
	}
	s := a.check.Snapshot()
	log.Printf("TG %d: talker stop %s (last level RMS %.1f / peak %.1f dBFS)",
		tg, callsign, s.RmsDbfs, s.PeakDbfs)
	a.mu.Lock()
	a.lastStop = time.Now()
	a.mu.Unlock()
	a.check.Stop()
	if a.echo != nil {
		a.echo.Finish()
	}
}

func (a *app) OnAudio(packet []byte) {
	if a.echo != nil && a.echo.Playing() {
		return
	}
	if !a.check.Active() {
		// Ignore late packets that arrive right after a talker stop.
		a.mu.Lock()
		recent := time.Since(a.lastStop) < time.Second
		a.mu.Unlock()
		if recent {
			return
		}
		// Audio may arrive before TalkerStart; start without callsign.
		a.check.Start("")
		if a.echo != nil {
			a.echo.Begin("")
		}
	}
	pcm, agc, ok := a.check.Process(packet)
	if !ok {
		return
	}
	a.stream.Publish(pcm)
	if a.echo != nil {
		a.echo.Add(packet, pcm, agc)
	}
}

func (a *app) OnFlush() {}

func main() {
	log.SetFlags(log.LstdFlags)

	cfg, showVersion, err := loadConfig(os.Args[1:])
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	if showVersion {
		fmt.Println("audiocheck-client", version)
		return
	}
	if err := cfg.validate(); err != nil {
		log.Fatalf("config: %v", err)
	}

	log.Printf("audiocheck-client %s: %s@%s:%d, TG %d",
		version, cfg.Callsign, cfg.Host, cfg.Port, cfg.TG)

	check, err := audiocheck.New(uint32(cfg.TG), cfg.MainsHz, cfg.HumHarmonics)
	if err != nil {
		log.Fatalf("opus decoder: %v", err)
	}
	check.SetAgcEnabled(cfg.AgcEnabled)
	if !check.SetTargetDbfs(cfg.TargetDbfs) {
		log.Fatalf("config: AGC target must be between %.0f and %.0f dBFS",
			audiocheck.MinTargetDbfs, audiocheck.MaxTargetDbfs)
	}

	a := &app{ownCallsign: cfg.Callsign, tg: uint32(cfg.TG), check: check}

	cl := reflector.New(reflector.Config{
		Host:     cfg.Host,
		Port:     cfg.Port,
		Callsign: cfg.Callsign,
		AuthKey:  cfg.AuthKey,
		TG:       uint32(cfg.TG),
		NodeInfo: map[string]any{
			"nodeLocation": cfg.NodeLocation,
			"sysop":        cfg.Sysop,
		},
	}, a)

	if cfg.StreamEnabled {
		a.stream = NewBroadcaster(cfg.MaxListeners)
		log.Printf("web audio stream enabled (max %d listeners)", cfg.MaxListeners)
	}

	if cfg.EchoEnabled {
		a.echo = NewEcho(cl, cfg.EchoDelay, cfg.EchoMax)
		if a.stream != nil {
			a.echo.onPlay = a.stream.Publish
		}
		log.Printf("echo mode enabled (delay %s, max %s)", cfg.EchoDelay, cfg.EchoMax)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv, err := newHTTPServer(cfg.HTTPAddr, cfg.WebDir, cfg.ReadOnly, check, cl, a)
	if err != nil {
		log.Fatalf("http: %v", err)
	}
	go func() {
		log.Printf("HTTP server listening on http://%s/", cfg.HTTPAddr)
		if err := srv.ListenAndServe(); err != nil && ctx.Err() == nil {
			log.Fatalf("http: %v", err)
		}
	}()

	cl.Run(ctx)

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
	log.Printf("stopped")
}
