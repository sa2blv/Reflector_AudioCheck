// Package audiocheck measures the audio level of an OPUS stream and
// optionally applies automatic gain control (AGC). Port of AudioCheck.cpp
// from the previous GeuReflector patch.
package audiocheck

import (
	"math"
	"sync"

	"github.com/OE9SAU/SVXLink_Git/GeuReflector_AudioCheck/audiocheck-client/internal/opus"
)

const (
	minGainDb     = -24.0
	maxGainDb     = 12.0
	attackSec     = 0.100
	releaseSec    = 1.0
	noiseGateDbfs = -34.0
	peakLimitDbfs = -1.0
	silenceDbfs   = -120.0

	MinTargetDbfs = -36.0
	MaxTargetDbfs = -6.0
)

func toDbfs(v float64) float64 {
	if v > 0 {
		return 20 * math.Log10(v)
	}
	return silenceDbfs
}

// Snapshot holds the current values (same format as /audiocheck.json).
type Snapshot struct {
	TG             uint32  `json:"tg"`
	Callsign       string  `json:"callsign"`
	Active         bool    `json:"active"`
	RmsDbfs        float64 `json:"rms_dbfs"`
	PeakDbfs       float64 `json:"peak_dbfs"`
	Clipping       bool    `json:"clipping"`
	TargetDbfs     float64 `json:"target_dbfs"`
	AgcEnabled     bool    `json:"agc_enabled"`
	OutputRmsDbfs  float64 `json:"output_rms_dbfs"`
	OutputPeakDbfs float64 `json:"output_peak_dbfs"`
	GainDb         float64 `json:"gain_db"`

	// Input spectrum (before AGC): level in dBFS per band.
	// The band centre frequencies are in SpectrumFrequencies().
	Spectrum []float64 `json:"spectrum"`

	// Mains hum detection
	Hum HumResult `json:"hum"`
}

type AudioCheck struct {
	mu  sync.Mutex
	dec *opus.Decoder
	pcm []float32

	tg         uint32
	callsign   string
	active     bool
	agcEnabled bool
	targetDbfs float64

	rmsDbfs, peakDbfs       float64
	clipping                bool
	outRmsDbfs, outPeakDbfs float64
	gainDb                  float64

	spec *spectrum
	hum  *humDetector
}

// New creates the level meter. mainsHz is the mains frequency for the hum
// detector (50 or 60, 0 disables it), humHarmonics the number of
// harmonics to check (including the fundamental).
func New(tg uint32, mainsHz float64, humHarmonics int) (*AudioCheck, error) {
	dec, err := opus.NewDecoder()
	if err != nil {
		return nil, err
	}
	a := &AudioCheck{
		dec:        dec,
		pcm:        make([]float32, opus.MaxPacketSamples),
		tg:         tg,
		targetDbfs: -12,
		spec:       newSpectrum(),
		hum:        newHumDetector(mainsHz, humHarmonics),
	}
	a.resetLevels()
	return a, nil
}

func (a *AudioCheck) resetLevels() {
	a.rmsDbfs, a.peakDbfs = silenceDbfs, silenceDbfs
	a.outRmsDbfs, a.outPeakDbfs = silenceDbfs, silenceDbfs
	a.clipping = false
	a.gainDb = 0
}

// Start begins a new measurement for the given talker.
func (a *AudioCheck) Start(callsign string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.callsign = callsign
	a.active = true
	a.resetLevels()
	a.spec.reset()
	a.hum.reset()
	a.dec.Reset()
}

// SetCallsign sets the callsign if audio arrived before TalkerStart.
func (a *AudioCheck) SetCallsign(callsign string) {
	a.mu.Lock()
	a.callsign = callsign
	a.mu.Unlock()
}

func (a *AudioCheck) Stop() {
	a.mu.Lock()
	a.active = false
	a.mu.Unlock()
}

func (a *AudioCheck) Active() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.active
}

func (a *AudioCheck) SetAgcEnabled(on bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.agcEnabled != on {
		a.agcEnabled = on
		a.gainDb = 0
	}
}

func (a *AudioCheck) SetTargetDbfs(v float64) bool {
	if math.IsNaN(v) || math.IsInf(v, 0) ||
		v < MinTargetDbfs || v > MaxTargetDbfs {
		return false
	}
	a.mu.Lock()
	a.targetDbfs = v
	a.mu.Unlock()
	return true
}

func (a *AudioCheck) Snapshot() Snapshot {
	a.mu.Lock()
	defer a.mu.Unlock()
	return Snapshot{
		TG:             a.tg,
		Callsign:       a.callsign,
		Active:         a.active,
		RmsDbfs:        a.rmsDbfs,
		PeakDbfs:       a.peakDbfs,
		Clipping:       a.clipping,
		TargetDbfs:     a.targetDbfs,
		AgcEnabled:     a.agcEnabled,
		OutputRmsDbfs:  a.outRmsDbfs,
		OutputPeakDbfs: a.outPeakDbfs,
		GainDb:         a.gainDb,
		Spectrum:       a.spec.snapshot(),
		Hum:            a.hum.snapshot(),
	}
}

// Process decodes one OPUS packet, measures the level and, if AGC is on,
// applies the gain. Returns the output PCM (identical to the input when
// AGC is off) and whether AGC was applied. The returned slice is a copy.
func (a *AudioCheck) Process(packet []byte) (out []float32, agc bool, ok bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !a.active || len(packet) == 0 || len(packet) > 1500 {
		return nil, false, false
	}

	count, err := a.dec.Decode(packet, a.pcm)
	if err != nil || count <= 0 {
		return nil, false, false
	}
	samples := a.pcm[:count]

	var sum float64
	var peak float32
	for _, s := range samples {
		sum += float64(s) * float64(s)
		if v := float32(math.Abs(float64(s))); v > peak {
			peak = v
		}
	}
	a.rmsDbfs = toDbfs(math.Sqrt(sum / float64(count)))
	a.peakDbfs = toDbfs(float64(peak))
	a.clipping = peak >= 0.999
	a.spec.add(samples)
	a.hum.add(samples)

	out = make([]float32, count)

	if !a.agcEnabled {
		copy(out, samples)
		a.gainDb = 0
		a.outRmsDbfs = a.rmsDbfs
		a.outPeakDbfs = a.peakDbfs
		return out, false, true
	}

	duration := float64(count) / opus.SampleRate
	desired := a.gainDb

	// Do not build up extra gain during speech pauses (noise gate).
	if a.rmsDbfs > noiseGateDbfs {
		desired = clamp(a.targetDbfs-a.rmsDbfs, minGainDb, maxGainDb)
	}
	// Keep peak headroom when choosing the gain.
	if peak > 0 {
		desired = math.Min(desired, peakLimitDbfs-a.peakDbfs)
	}
	desired = clamp(desired, minGainDb, maxGainDb)

	// Reduce gain fast (attack), increase it slowly (release).
	tau := releaseSec
	if desired < a.gainDb {
		tau = attackSec
	}
	alpha := 1 - math.Exp(-duration/tau)
	a.gainDb += alpha * (desired - a.gainDb)

	gain := float32(math.Pow(10, a.gainDb/20))
	limit := float32(math.Pow(10, peakLimitDbfs/20))

	var outSum float64
	var outPeak float32
	for i, s := range samples {
		v := s * gain
		if v > limit {
			v = limit
		} else if v < -limit {
			v = -limit
		}
		out[i] = v
		outSum += float64(v) * float64(v)
		if av := float32(math.Abs(float64(v))); av > outPeak {
			outPeak = av
		}
	}
	a.outRmsDbfs = toDbfs(math.Sqrt(outSum / float64(count)))
	a.outPeakDbfs = toDbfs(float64(outPeak))
	return out, true, true
}

func clamp(v, lo, hi float64) float64 {
	return math.Max(lo, math.Min(hi, v))
}
