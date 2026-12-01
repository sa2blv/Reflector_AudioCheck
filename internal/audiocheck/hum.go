package audiocheck

// Mains hum detector.
//
// Hum from the mains (50 Hz in Europe, 60 Hz in North America) and its
// harmonics shows up as narrow, steady tones at exact multiples of the
// mains frequency. Speech also has harmonics, but its pitch moves all
// the time, so over a one second window it does not form narrow peaks.
//
// Every humStep samples the last humWindow samples (1 s, about 1 Hz
// resolution) are analysed with the Goertzel algorithm at every harmonic
// k*f0 and at reference frequencies a few Hz beside it. A harmonic counts
// as "present" when it is clearly above its neighbourhood (prominence)
// and loud enough to matter.
//
// Note: the OPUS (SILK) encoder high-pass filters below about 60-80 Hz,
// so a 50 Hz fundamental is often weak while 100/150/200 Hz remain.
//
// Test tones: a steady test tone that happens to be a multiple of the
// mains frequency (e.g. 1000 Hz = 20 x 50 Hz) looks exactly like a hum
// harmonic. In addition OPUS codes in 20 ms frames, which adds small
// sidebands every 50 Hz around a strong steady tone. Therefore:
//   - a harmonic (from humToneMinOrder up) that carries a large part of the
//     total power is treated as a test tone, and harmonics within
//     humToneGuardHz of it are ignored;
//   - hum is only reported if at least one harmonic up to humLowMaxOrder
//     is present, because real mains hum is always strongest there.

import (
	"math"
	"sort"

	"github.com/OE9SAU/SVXLink_Git/GeuReflector_AudioCheck/audiocheck-client/internal/opus"
)

const (
	humWindow        = opus.SampleRate     // 1 s
	humStep          = opus.SampleRate / 4 // analyse every 250 ms
	humMaxHz         = 1000.0              // highest harmonic analysed
	humMinProminence = 12.0                // dB above neighbourhood
	humMinLevel      = -75.0               // dBFS (RMS) to be relevant
	humStrongProm    = 20.0                // one very clear harmonic is enough
	humLowMaxOrder   = 6                   // hum needs a present harmonic up to 6*f0
	humToneMinOrder  = 4                   // test tone check from 4*f0 up
	humToneShare     = 0.25                // share of total power that marks a test tone
	humToneGuardHz   = 500.0               // ignore harmonics this close to a test tone
)

// humRefOffsets are the neighbour frequencies (Hz) used as noise reference.
var humRefOffsets = []float64{-12, -8, 8, 12}

type HumHarmonic struct {
	Hz           float64 `json:"hz"`
	LevelDbfs    float64 `json:"dbfs"`          // RMS level of the tone
	ProminenceDb float64 `json:"prominence_db"` // level above neighbourhood
	Present      bool    `json:"present"`
	Ignored      bool    `json:"ignored"` // test tone or codec artefact
}

// HumResult is reported in /audiocheck.json under "hum".
type HumResult struct {
	Enabled   bool    `json:"enabled"`
	Analysed  bool    `json:"analysed"` // at least 1 s of audio analysed in this transmission
	MainsHz   float64 `json:"mains_hz"`
	Detected  bool    `json:"detected"`   // hum in the last analysed second
	LevelDbfs float64 `json:"level_dbfs"` // total RMS level of present harmonics

	// Summary of the current/last transmission
	DetectedInTx  bool    `json:"detected_in_tx"`
	MaxLevelDbfs  float64 `json:"max_level_dbfs"`
	PresentInTxHz []int   `json:"present_in_tx_hz"`

	Harmonics []HumHarmonic `json:"harmonics"`
}

type humDetector struct {
	mainsHz float64
	ring    []float32
	pos     int
	filled  int
	since   int
	window  []float64
	wsum    float64

	result  HumResult
	txSeen  map[int]bool
	enabled bool
}

func newHumDetector(mainsHz float64, harmonics int) *humDetector {
	h := &humDetector{
		mainsHz: mainsHz,
		enabled: mainsHz > 0 && harmonics > 0,
		ring:    make([]float32, humWindow),
		window:  make([]float64, humWindow),
	}
	for i := range h.window {
		h.window[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(humWindow-1))
		h.wsum += h.window[i]
	}
	if h.enabled {
		for k := 1; k <= harmonics && float64(k)*mainsHz <= humMaxHz; k++ {
			h.result.Harmonics = append(h.result.Harmonics,
				HumHarmonic{Hz: float64(k) * mainsHz})
		}
	}
	h.result.Enabled = h.enabled
	h.result.MainsHz = mainsHz
	h.reset()
	return h
}

// reset starts a new transmission.
func (h *humDetector) reset() {
	for i := range h.ring {
		h.ring[i] = 0
	}
	h.pos, h.filled, h.since = 0, 0, 0
	h.txSeen = map[int]bool{}
	h.result.Detected = false
	h.result.Analysed = false
	h.result.DetectedInTx = false
	h.result.LevelDbfs = silenceDbfs
	h.result.MaxLevelDbfs = silenceDbfs
	h.result.PresentInTxHz = []int{}
	for i := range h.result.Harmonics {
		h.result.Harmonics[i].LevelDbfs = silenceDbfs
		h.result.Harmonics[i].ProminenceDb = 0
		h.result.Harmonics[i].Present = false
		h.result.Harmonics[i].Ignored = false
	}
}

func (h *humDetector) add(samples []float32) {
	if !h.enabled {
		return
	}
	for _, v := range samples {
		h.ring[h.pos] = v
		h.pos = (h.pos + 1) % humWindow
	}
	h.filled += len(samples)
	h.since += len(samples)
	// Need a full window for 1 Hz resolution.
	if h.filled < humWindow || h.since < humStep {
		return
	}
	h.since = 0
	h.analyse()
}

// toneDbfs returns the RMS level (dBFS) of a sine at freq in the window.
func (h *humDetector) toneDbfs(freq float64) float64 {
	// Goertzel algorithm on the windowed signal
	w := 2 * math.Pi * freq / opus.SampleRate
	coeff := 2 * math.Cos(w)
	var s1, s2 float64
	for i := 0; i < humWindow; i++ {
		x := float64(h.ring[(h.pos+i)%humWindow]) * h.window[i]
		s0 := x + coeff*s1 - s2
		s2, s1 = s1, s0
	}
	re := s1 - s2*math.Cos(w)
	im := s2 * math.Sin(w)
	amp := 2 * math.Hypot(re, im) / h.wsum // peak amplitude of the sine
	rms := amp / math.Sqrt2
	if rms <= 0 {
		return silenceDbfs
	}
	return math.Max(silenceDbfs, 20*math.Log10(rms))
}

func (h *humDetector) analyse() {
	// Total signal power (mean square) of the window
	var total float64
	for _, v := range h.ring {
		total += float64(v) * float64(v)
	}
	total /= float64(len(h.ring))

	hs := h.result.Harmonics
	levels := make([]float64, len(hs))
	for i := range hs {
		levels[i] = h.toneDbfs(hs[i].Hz)
		hs[i].Ignored = false
	}

	// Find test tones and ignore harmonics around them.
	for i := range hs {
		order := i + 1
		pow := math.Pow(10, levels[i]/10)
		if order >= humToneMinOrder && total > 0 && pow >= humToneShare*total {
			for j := range hs {
				if math.Abs(hs[j].Hz-hs[i].Hz) <= humToneGuardHz &&
					j+1 >= humToneMinOrder {
					hs[j].Ignored = true
				}
			}
		}
	}

	var totalPow float64
	present, maxProm, lowPresent := 0, 0.0, false
	for i := range hs {
		hm := &hs[i]
		level := levels[i]

		// Noise reference: mean power of the neighbour frequencies
		var refPow float64
		for _, off := range humRefOffsets {
			refPow += math.Pow(10, h.toneDbfs(hm.Hz+off)/10)
		}
		ref := 10 * math.Log10(refPow/float64(len(humRefOffsets))+1e-20)

		hm.LevelDbfs = math.Round(level*10) / 10
		hm.ProminenceDb = math.Round((level-ref)*10) / 10
		hm.Present = !hm.Ignored &&
			hm.ProminenceDb >= humMinProminence && level >= humMinLevel
		if hm.Present {
			present++
			totalPow += math.Pow(10, level/10)
			maxProm = math.Max(maxProm, hm.ProminenceDb)
			if i+1 <= humLowMaxOrder {
				lowPresent = true
			}
		}
	}

	r := &h.result
	r.Analysed = true
	r.Detected = lowPresent && (present >= 2 || maxProm >= humStrongProm)
	r.LevelDbfs = silenceDbfs
	if r.Detected && totalPow > 0 {
		r.LevelDbfs = math.Round(10*math.Log10(totalPow)*10) / 10
	}
	if r.Detected {
		r.DetectedInTx = true
		r.MaxLevelDbfs = math.Max(r.MaxLevelDbfs, r.LevelDbfs)
		for _, hm := range hs {
			if hm.Present && !h.txSeen[int(hm.Hz)] {
				h.txSeen[int(hm.Hz)] = true
				r.PresentInTxHz = append(r.PresentInTxHz, int(hm.Hz))
			}
		}
		sort.Ints(r.PresentInTxHz)
	}
}

func (h *humDetector) snapshot() HumResult {
	r := h.result
	r.Harmonics = append([]HumHarmonic(nil), h.result.Harmonics...)
	r.PresentInTxHz = append([]int{}, h.result.PresentInTxHz...)
	return r
}
