package audiocheck

import (
	"math"
	"testing"
)

// A 1 kHz sine at -20 dBFS RMS (-17 dBFS peak) must show up at about
// -17 dBFS in the band containing 1 kHz and much lower far away from it.
func TestSpectrumSine(t *testing.T) {
	s := newSpectrum()
	amp := math.Pow(10, -20.0/20) * math.Sqrt2
	buf := make([]float32, 320)
	n := 0
	for p := 0; p < 10; p++ {
		for i := range buf {
			buf[i] = float32(amp * math.Sin(2*math.Pi*1000*float64(n)/16000))
			n++
		}
		s.add(buf)
	}
	freqs := SpectrumFrequencies()
	best, bestDb := 0, -200.0
	for i, v := range s.levels {
		if v > bestDb {
			best, bestDb = i, v
		}
	}
	if math.Abs(freqs[best]-1000) > 100 {
		t.Errorf("peak at %.0f Hz, want ~1000 Hz", freqs[best])
	}
	if math.Abs(bestDb-(-17)) > 1.5 {
		t.Errorf("peak level %.1f dBFS, want ~-17", bestDb)
	}
	if far := s.levels[len(s.levels)-1]; far > -60 {
		t.Errorf("level at %.0f Hz is %.1f dBFS, want < -60", freqs[len(freqs)-1], far)
	}
	for i := 1; i < len(freqs); i++ {
		if freqs[i] <= freqs[i-1] {
			t.Fatalf("band frequencies not increasing at %d", i)
		}
	}
}
