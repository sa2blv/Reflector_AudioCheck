package main

// Live audio stream for the web page.
//
// GET /audiocheck/stream returns an endless HTTP response with raw PCM:
// 16 kHz, mono, signed 16 bit little endian. The browser reads it with
// fetch() and plays it with the Web Audio API.
//
// The stream carries what is heard on the AudioCheck TG: the received
// audio (after AGC if AGC is on) and, in echo mode, the echo playback.

import (
	"encoding/binary"
	"log"
	"math"
	"net/http"
	"sync"
	"time"
)

const (
	streamQueue     = 64               // buffered chunks per listener (~1.3 s)
	streamKeepalive = 15 * time.Second // keeps proxies from closing idle streams
)

type Broadcaster struct {
	mu   sync.Mutex
	max  int
	subs map[chan []byte]struct{}
}

func NewBroadcaster(maxListeners int) *Broadcaster {
	return &Broadcaster{max: maxListeners, subs: map[chan []byte]struct{}{}}
}

func (b *Broadcaster) Listeners() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.subs)
}

// Publish sends float PCM to all listeners. Slow listeners lose audio
// instead of blocking the reflector connection.
func (b *Broadcaster) Publish(pcm []float32) {
	if b == nil || len(pcm) == 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.subs) == 0 {
		return
	}
	data := make([]byte, 2*len(pcm))
	for i, v := range pcm {
		s := math.Max(-1, math.Min(1, float64(v)))
		binary.LittleEndian.PutUint16(data[2*i:], uint16(int16(s*32767)))
	}
	for ch := range b.subs {
		select {
		case ch <- data:
		default: // listener too slow, drop this chunk
		}
	}
}

func (b *Broadcaster) subscribe() (chan []byte, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.subs) >= b.max {
		return nil, false
	}
	ch := make(chan []byte, streamQueue)
	b.subs[ch] = struct{}{}
	return ch, true
}

func (b *Broadcaster) unsubscribe(ch chan []byte) {
	b.mu.Lock()
	delete(b.subs, ch)
	b.mu.Unlock()
}

func (b *Broadcaster) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming not supported", http.StatusInternalServerError)
		return
	}
	ch, ok := b.subscribe()
	if !ok {
		http.Error(w, "too many listeners", http.StatusServiceUnavailable)
		return
	}
	defer b.unsubscribe(ch)

	log.Printf("stream: listener connected from %s (%d listening)",
		r.RemoteAddr, b.Listeners())
	defer func() {
		log.Printf("stream: listener %s disconnected", r.RemoteAddr)
	}()

	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("X-Audio-Format", "s16le;rate=16000;channels=1")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no") // nginx: do not buffer the stream
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	keepalive := time.NewTicker(streamKeepalive)
	defer keepalive.Stop()
	silence := make([]byte, 4) // two silent samples

	for {
		select {
		case <-r.Context().Done():
			return
		case data := <-ch:
			if _, err := w.Write(data); err != nil {
				return
			}
			flusher.Flush()
			keepalive.Reset(streamKeepalive)
		case <-keepalive.C:
			if _, err := w.Write(silence); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}
