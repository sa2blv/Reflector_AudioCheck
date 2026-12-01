package audiocheck

import (
	"math"
	"math/rand"
	"testing"
)

func feed(h *humDetector, seconds float64, gen func(n int) float64) {
	buf := make([]float32, 320)
	n := 0
	for i := 0; i < int(seconds*50); i++ {
		for j := range buf {
			buf[j] = float32(gen(n))
			n++
		}
		h.add(buf)
	}
}

func sine(f, rmsDb float64, n int) float64 {
	return math.Pow(10, rmsDb/20) * math.Sqrt2 * math.Sin(2*math.Pi*f*float64(n)/16000)
}

func TestHumDetected(t *testing.T) {
	h := newHumDetector(50, 20)
	rng := rand.New(rand.NewSource(1))
	feed(h, 2, func(n int) float64 {
		return sine(100, -45, n) + sine(150, -50, n) + sine(250, -55, n) +
			rng.NormFloat64()*math.Pow(10, -40.0/20) // noise floor
	})
	r := h.snapshot()
	if !r.Detected || !r.DetectedInTx {
		t.Fatalf("hum not detected: %+v", r)
	}
	for _, hm := range r.Harmonics {
		switch hm.Hz {
		case 100:
			if !hm.Present || math.Abs(hm.LevelDbfs+45) > 1 {
				t.Errorf("100 Hz: %+v, want present at -45 dBFS", hm)
			}
		case 150, 250:
			if !hm.Present {
				t.Errorf("%v Hz not present: %+v", hm.Hz, hm)
			}
		case 50, 200, 300:
			if hm.Present {
				t.Errorf("%v Hz falsely present: %+v", hm.Hz, hm)
			}
		}
	}
}

func TestHum60(t *testing.T) {
	h := newHumDetector(60, 20)
	feed(h, 2, func(n int) float64 { return sine(120, -50, n) + sine(180, -50, n) })
	if !h.snapshot().Detected {
		t.Fatal("60 Hz hum not detected")
	}
}

// Speech-like signal: harmonic series with a moving pitch must not be
// reported as hum, even though harmonics pass 100/150/200 Hz.
func TestHumNotSpeech(t *testing.T) {
	h := newHumDetector(50, 20)
	rng := rand.New(rand.NewSource(2))
	phase := make([]float64, 30)
	feed(h, 4, func(n int) float64 {
		tm := float64(n) / 16000
		f0 := 140 + 40*math.Sin(2*math.Pi*1.3*tm) + 15*math.Sin(2*math.Pi*4.1*tm)
		var v float64
		for k := 1; k < 30; k++ {
			phase[k] += 2 * math.Pi * f0 * float64(k) / 16000
			v += math.Sin(phase[k]) * 0.08 / float64(k)
		}
		return v + rng.NormFloat64()*0.003
	})
	if r := h.snapshot(); r.DetectedInTx {
		t.Fatalf("speech reported as hum: %+v", r.PresentInTxHz)
	}
}

func TestHumNoise(t *testing.T) {
	h := newHumDetector(50, 20)
	rng := rand.New(rand.NewSource(3))
	feed(h, 3, func(int) float64 { return rng.NormFloat64() * 0.05 })
	if r := h.snapshot(); r.DetectedInTx {
		t.Fatalf("noise reported as hum: %+v", r.PresentInTxHz)
	}
}

// A 1 kHz test tone (= 20 x 50 Hz) is not hum.
func TestHumTestToneOnly(t *testing.T) {
	h := newHumDetector(50, 20)
	feed(h, 3, func(n int) float64 { return sine(1000, -20, n) })
	if r := h.snapshot(); r.DetectedInTx {
		t.Fatalf("1 kHz test tone reported as hum: %v", r.PresentInTxHz)
	}
}

// Test tone with codec-like sidebands every 50 Hz plus real hum: only the
// real hum harmonics may be reported.
func TestHumWithTestTone(t *testing.T) {
	h := newHumDetector(50, 20)
	feed(h, 3, func(n int) float64 {
		v := sine(1000, -22, n) + sine(100, -48, n) + sine(150, -52, n)
		for k := 1; k <= 8; k++ { // sidebands 950, 900, ... 600 Hz
			v += sine(1000-50*float64(k), -50-3*float64(k), n)
		}
		return v
	})
	r := h.snapshot()
	if !r.DetectedInTx {
		t.Fatal("hum not detected next to test tone")
	}
	for _, hz := range r.PresentInTxHz {
		if hz != 100 && hz != 150 {
			t.Errorf("unexpected harmonic %d Hz in %v", hz, r.PresentInTxHz)
		}
	}
}

// Only high harmonics (no low order hum) are not reported as mains hum.
func TestHumNeedsLowOrder(t *testing.T) {
	h := newHumDetector(50, 20)
	feed(h, 2, func(n int) float64 { return sine(700, -50, n) + sine(750, -50, n) + sine(5000, -20, n) })
	if r := h.snapshot(); r.DetectedInTx {
		t.Fatalf("high harmonics alone reported as hum: %v", r.PresentInTxHz)
	}
}
