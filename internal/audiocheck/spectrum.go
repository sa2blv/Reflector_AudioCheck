package audiocheck

// Spectrum analyser for the AudioCheck web page.
//
// The last fftSize input samples are kept in a ring buffer. After every
// received packet an FFT (Hann window) is calculated and the power is
// grouped into logarithmically spaced frequency bands. The band levels
// rise immediately and fall with spectrumDecay dB per second, like a
// classic analyser display.

import (
	"math"
	"math/cmplx"

	"github.com/OE9SAU/SVXLink_Git/GeuReflector_AudioCheck/audiocheck-client/internal/opus"
)

const (
	fftSize       = 1024 // 64 ms at 16 kHz, 15.6 Hz bin spacing
	spectrumBands = 48
	spectrumLowHz = 80.0
	spectrumMaxHz = opus.SampleRate / 2.0
	spectrumFloor = -100.0 // dBFS
	spectrumDecay = 40.0   // dB per second
)

type spectrum struct {
	ring    []float32
	pos     int
	filled  int
	window  []float64
	buf     []complex128
	bandLo  []int // first FFT bin of each band
	bandHi  []int // last FFT bin of each band (inclusive)
	centers []float64
	levels  []float64 // dBFS per band
	norm    float64
}

func newSpectrum() *spectrum {
	s := &spectrum{
		ring:    make([]float32, fftSize),
		window:  make([]float64, fftSize),
		buf:     make([]complex128, fftSize),
		bandLo:  make([]int, spectrumBands),
		bandHi:  make([]int, spectrumBands),
		centers: make([]float64, spectrumBands),
		levels:  make([]float64, spectrumBands),
	}

	// Hann window. The sum of the window is used to normalise the result
	// so that a full scale sine shows as 0 dBFS.
	var wsum float64
	for i := range s.window {
		s.window[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(fftSize-1))
		wsum += s.window[i]
	}
	s.norm = 2 / wsum

	// Logarithmic band edges between spectrumLowHz and spectrumMaxHz.
	binHz := float64(opus.SampleRate) / fftSize
	ratio := math.Pow(spectrumMaxHz/spectrumLowHz, 1.0/spectrumBands)
	for b := 0; b < spectrumBands; b++ {
		lo := spectrumLowHz * math.Pow(ratio, float64(b))
		hi := lo * ratio
		s.centers[b] = math.Sqrt(lo * hi)
		s.bandLo[b] = int(math.Ceil(lo / binHz))
		s.bandHi[b] = int(math.Floor(hi / binHz))
		if s.bandHi[b] < s.bandLo[b] {
			// Narrow low bands: use the nearest bin.
			s.bandLo[b] = int(math.Round(s.centers[b] / binHz))
			s.bandHi[b] = s.bandLo[b]
		}
		if s.bandHi[b] > fftSize/2 {
			s.bandHi[b] = fftSize / 2
		}
	}
	s.reset()
	return s
}

func (s *spectrum) reset() {
	for i := range s.ring {
		s.ring[i] = 0
	}
	s.pos, s.filled = 0, 0
	for i := range s.levels {
		s.levels[i] = spectrumFloor
	}
}

// add appends samples and updates the band levels.
func (s *spectrum) add(samples []float32) {
	for _, v := range samples {
		s.ring[s.pos] = v
		s.pos = (s.pos + 1) % fftSize
	}
	s.filled += len(samples)
	if s.filled < fftSize/2 {
		return // not enough audio yet
	}

	for i := 0; i < fftSize; i++ {
		v := float64(s.ring[(s.pos+i)%fftSize])
		s.buf[i] = complex(v*s.window[i], 0)
	}
	fft(s.buf)

	decay := spectrumDecay * float64(len(samples)) / opus.SampleRate
	for b := 0; b < spectrumBands; b++ {
		var maxMag float64
		for k := s.bandLo[b]; k <= s.bandHi[b]; k++ {
			if m := cmplx.Abs(s.buf[k]); m > maxMag {
				maxMag = m
			}
		}
		db := spectrumFloor
		if maxMag > 0 {
			db = math.Max(spectrumFloor, 20*math.Log10(maxMag*s.norm))
		}
		// Rise immediately, fall slowly.
		if fallen := s.levels[b] - decay; db < fallen {
			db = fallen
		}
		s.levels[b] = math.Min(0, db)
	}
}

func (s *spectrum) snapshot() []float64 {
	out := make([]float64, len(s.levels))
	for i, v := range s.levels {
		out[i] = math.Round(v*10) / 10
	}
	return out
}

// SpectrumFrequencies returns the centre frequency (Hz) of every band.
func SpectrumFrequencies() []float64 {
	s := newSpectrum()
	out := make([]float64, len(s.centers))
	for i, f := range s.centers {
		out[i] = math.Round(f)
	}
	return out
}

// fft is an in-place iterative radix-2 FFT. len(x) must be a power of 2.
func fft(x []complex128) {
	n := len(x)
	// Bit reversal permutation
	for i, j := 1, 0; i < n; i++ {
		bit := n >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j ^= bit
		if i < j {
			x[i], x[j] = x[j], x[i]
		}
	}
	// Butterflies
	for size := 2; size <= n; size <<= 1 {
		w := cmplx.Exp(complex(0, -2*math.Pi/float64(size)))
		for start := 0; start < n; start += size {
			wk := complex(1, 0)
			for k := 0; k < size/2; k++ {
				a := x[start+k]
				b := x[start+k+size/2] * wk
				x[start+k] = a + b
				x[start+k+size/2] = a - b
				wk *= w
			}
		}
	}
}
