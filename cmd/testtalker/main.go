// testtalker: test tool. Logs in as a second node, sends a sine tone with a
// known level on the AudioCheck TG and measures any echo that comes back.
//
//	go run ./cmd/testtalker -host 127.0.0.1 -callsign TEST1 -auth-key xxx -level -20
package main

import (
	"context"
	"flag"
	"log"
	"math"
	"sync"
	"time"

	"github.com/OE9SAU/SVXLink_Git/GeuReflector_AudioCheck/audiocheck-client/internal/opus"
	"github.com/OE9SAU/SVXLink_Git/GeuReflector_AudioCheck/audiocheck-client/internal/reflector"
)

type h struct {
	connected chan struct{}
	once      sync.Once
	dec       *opus.Decoder
	mu        sync.Mutex
	sum       float64
	n         int
	peak      float64
}

func (x *h) OnConnected([]string)               { x.once.Do(func() { close(x.connected) }) }
func (x *h) OnDisconnected(err error)           {}
func (x *h) OnTalkerStart(tg uint32, cs string) { log.Printf("TalkerStart TG %d %s", tg, cs) }
func (x *h) OnTalkerStop(tg uint32, cs string)  { log.Printf("TalkerStop  TG %d %s", tg, cs) }
func (x *h) OnFlush()                           {}
func (x *h) OnAudio(p []byte) {
	pcm := make([]float32, opus.MaxPacketSamples)
	n, err := x.dec.Decode(p, pcm)
	if err != nil {
		return
	}
	x.mu.Lock()
	for _, s := range pcm[:n] {
		x.sum += float64(s) * float64(s)
		x.peak = math.Max(x.peak, math.Abs(float64(s)))
	}
	x.n += n
	x.mu.Unlock()
}

func main() {
	host := flag.String("host", "127.0.0.1", "")
	port := flag.Int("port", 5300, "")
	cs := flag.String("callsign", "TEST1", "")
	key := flag.String("auth-key", "", "")
	tg := flag.Int("tg", 9998, "")
	level := flag.Float64("level", -20, "RMS level of the test tone in dBFS")
	dur := flag.Duration("dur", 3*time.Second, "")
	tone := flag.Bool("tone", true, "send the 1 kHz test tone")
	hum := flag.Float64("hum", 0, "add mains hum (100/150/250 Hz) at this RMS level in dBFS, 0 = off")
	wait := flag.Duration("wait", 6*time.Second, "time to wait for the echo")
	flag.Parse()

	dec, _ := opus.NewDecoder()
	x := &h{connected: make(chan struct{}), dec: dec}
	cl := reflector.New(reflector.Config{Host: *host, Port: *port,
		Callsign: *cs, AuthKey: *key, TG: uint32(*tg)}, x)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go cl.Run(ctx)

	select {
	case <-x.connected:
	case <-time.After(10 * time.Second):
		log.Fatal("could not connect")
	}
	time.Sleep(500 * time.Millisecond)

	enc, _ := opus.NewEncoder()
	amp := math.Pow(10, *level/20) * math.Sqrt2 // sine: peak = RMS * sqrt(2)
	if !*tone {
		amp = 0
	}
	humAmp := 0.0
	if *hum < 0 {
		humAmp = math.Pow(10, *hum/20) * math.Sqrt2
	}
	frame := make([]float32, 320)
	t := 0
	start := time.Now()
	frames := int(dur.Seconds() * 50)
	log.Printf("sending %d ms: tone=%v (RMS %.1f dBFS), hum=%v dBFS", frames*20, *tone, *level, *hum)
	for i := 0; i < frames; i++ {
		for j := range frame {
			ts := float64(t) / 16000
			v := amp * math.Sin(2*math.Pi*1000*ts)
			v += humAmp * (math.Sin(2*math.Pi*100*ts) +
				0.6*math.Sin(2*math.Pi*150*ts) + 0.4*math.Sin(2*math.Pi*250*ts))
			frame[j] = float32(v)
			t++
		}
		pkt, err := enc.Encode(frame)
		if err != nil {
			log.Fatal(err)
		}
		if err := cl.SendAudio(pkt); err != nil {
			log.Fatal(err)
		}
		time.Sleep(time.Until(start.Add(time.Duration(i+1) * 20 * time.Millisecond)))
	}
	_ = cl.SendFlush()
	log.Printf("PTT off, waiting %s for echo ...", *wait)
	time.Sleep(*wait)

	x.mu.Lock()
	defer x.mu.Unlock()
	if x.n == 0 {
		log.Printf("no echo received")
		return
	}
	log.Printf("echo: %.2f s, RMS %.1f dBFS, peak %.1f dBFS",
		float64(x.n)/16000, 20*math.Log10(math.Sqrt(x.sum/float64(x.n))),
		20*math.Log10(x.peak))
}
