package main

// Echo mode (optional): the transmission on the AudioCheck TG is recorded
// and played back after PTT release.
// AGC off: the original OPUS packets are sent back unchanged.
// AGC on:  the AGC-processed signal is re-encoded.

import (
	"context"
	"log"
	"sync"
	"time"

	"github.com/OE9SAU/SVXLink_Git/GeuReflector_AudioCheck/audiocheck-client/internal/opus"
)

const echoFrameSamples = opus.SampleRate * 20 / 1000 // 20 ms

type echoFrame struct {
	packet []byte
	pcm    []float32
	agc    bool
}

type audioSender interface {
	SendAudio(packet []byte) error
	SendFlush() error
}

type Echo struct {
	sender audioSender
	// onPlay receives the PCM of every packet sent (web stream), may be nil
	onPlay func(pcm []float32)
	delay  time.Duration
	maxLen time.Duration
	minLen time.Duration

	mu        sync.Mutex
	recording bool
	callsign  string
	frames    []echoFrame
	samples   int
	cancel    context.CancelFunc
	playing   bool
}

func NewEcho(sender audioSender, delay, maxLen time.Duration) *Echo {
	return &Echo{
		sender: sender,
		delay:  delay,
		maxLen: maxLen,
		minLen: 500 * time.Millisecond,
	}
}

func (e *Echo) Playing() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.playing
}

// Begin starts a new recording and aborts any running playback.
func (e *Echo) Begin(callsign string) {
	e.Abort()
	e.mu.Lock()
	e.recording = true
	e.callsign = callsign
	e.frames = nil
	e.samples = 0
	e.mu.Unlock()
}

func (e *Echo) SetCallsign(callsign string) {
	e.mu.Lock()
	e.callsign = callsign
	e.mu.Unlock()
}

func (e *Echo) Add(packet []byte, pcm []float32, agc bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.recording {
		return
	}
	maxSamples := int(e.maxLen.Seconds() * opus.SampleRate)
	if e.samples+len(pcm) > maxSamples {
		return
	}
	p := make([]byte, len(packet))
	copy(p, packet)
	e.frames = append(e.frames, echoFrame{packet: p, pcm: pcm, agc: agc})
	e.samples += len(pcm)
}

// Finish ends the recording and starts the delayed playback.
func (e *Echo) Finish() {
	e.mu.Lock()
	if !e.recording {
		e.mu.Unlock()
		return
	}
	e.recording = false
	frames := e.frames
	callsign := e.callsign
	e.frames = nil
	dur := time.Duration(e.samples) * time.Second / opus.SampleRate
	if dur < e.minLen {
		e.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	e.cancel = cancel
	e.playing = true
	e.mu.Unlock()

	go e.play(ctx, frames, callsign, dur)
}

// Abort stops a running playback (e.g. a new talker started).
func (e *Echo) Abort() {
	e.mu.Lock()
	cancel := e.cancel
	e.cancel = nil
	e.recording = false
	e.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (e *Echo) play(ctx context.Context, frames []echoFrame,
	callsign string, dur time.Duration) {

	defer func() {
		e.mu.Lock()
		e.playing = false
		e.mu.Unlock()
	}()

	select {
	case <-ctx.Done():
		return
	case <-time.After(e.delay):
	}

	packets, pcms, err := buildEchoPackets(frames)
	if err != nil {
		log.Printf("echo: encoding failed: %v", err)
		return
	}

	log.Printf("echo: playing back %s (%.1f s)", callsign, dur.Seconds())

	start := time.Now()
	var offset time.Duration
	sent := false
	for i, pkt := range packets {
		// Real-time pacing; the first 60 ms are sent at once as a pre-buffer.
		wait := time.Until(start.Add(offset - 60*time.Millisecond))
		if wait > 0 {
			select {
			case <-ctx.Done():
				if sent {
					_ = e.sender.SendFlush()
				}
				log.Printf("echo: playback aborted")
				return
			case <-time.After(wait):
			}
		}
		if err := e.sender.SendAudio(pkt); err != nil {
			log.Printf("echo: send failed: %v", err)
			return
		}
		sent = true
		if e.onPlay != nil {
			e.onPlay(pcms[i])
		}
		n := opus.PacketSamples(pkt)
		if n <= 0 {
			n = echoFrameSamples
		}
		offset += time.Duration(n) * time.Second / opus.SampleRate
	}
	// Wait until the transmission has ended, then send talker stop.
	select {
	case <-ctx.Done():
	case <-time.After(time.Until(start.Add(offset))):
	}
	_ = e.sender.SendFlush()
}

// buildEchoPackets returns the OPUS packets to send and the matching PCM
// of each packet (for the web stream).
func buildEchoPackets(frames []echoFrame) ([][]byte, [][]float32, error) {
	anyAgc := false
	for _, f := range frames {
		if f.agc {
			anyAgc = true
			break
		}
	}
	if !anyAgc {
		pkts := make([][]byte, 0, len(frames))
		pcms := make([][]float32, 0, len(frames))
		for _, f := range frames {
			pkts = append(pkts, f.packet)
			pcms = append(pcms, f.pcm)
		}
		return pkts, pcms, nil
	}

	enc, err := opus.NewEncoder()
	if err != nil {
		return nil, nil, err
	}
	defer enc.Close()

	var pcm []float32
	for _, f := range frames {
		pcm = append(pcm, f.pcm...)
	}
	if rem := len(pcm) % echoFrameSamples; rem != 0 {
		pcm = append(pcm, make([]float32, echoFrameSamples-rem)...)
	}
	pkts := make([][]byte, 0, len(pcm)/echoFrameSamples)
	pcms := make([][]float32, 0, len(pcm)/echoFrameSamples)
	for i := 0; i < len(pcm); i += echoFrameSamples {
		chunk := pcm[i : i+echoFrameSamples]
		pkt, err := enc.Encode(chunk)
		if err != nil {
			return nil, nil, err
		}
		pkts = append(pkts, pkt)
		pcms = append(pcms, chunk)
	}
	return pkts, pcms, nil
}
