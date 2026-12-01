package main

import (
	"embed"
	"encoding/json"
	"io/fs"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/OE9SAU/SVXLink_Git/GeuReflector_AudioCheck/audiocheck-client/internal/audiocheck"
	"github.com/OE9SAU/SVXLink_Git/GeuReflector_AudioCheck/audiocheck-client/internal/reflector"
)

//go:embed web/*
var embeddedWeb embed.FS

type statusResponse struct {
	audiocheck.Snapshot
	EchoEnabled bool             `json:"echo_enabled"`
	EchoPlaying bool             `json:"echo_playing"`
	StreamOn    bool             `json:"stream_enabled"`
	Listeners   int              `json:"listeners"`
	SpectrumHz  []float64        `json:"spectrum_hz"`
	Reflector   reflector.Status `json:"reflector"`
}

func writeJSON(w http.ResponseWriter, r *http.Request, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	if r.Method != http.MethodHead {
		_ = json.NewEncoder(w).Encode(v)
	}
}

func newHTTPServer(addr, webDir string, readOnly bool,
	check *audiocheck.AudioCheck, cl *reflector.Client, a *app) (*http.Server, error) {

	var webFS fs.FS
	if webDir != "" {
		webFS = os.DirFS(webDir)
	} else {
		sub, err := fs.Sub(embeddedWeb, "web")
		if err != nil {
			return nil, err
		}
		webFS = sub
	}

	mux := http.NewServeMux()

	spectrumHz := audiocheck.SpectrumFrequencies()

	status := func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		resp := statusResponse{
			Snapshot:    check.Snapshot(),
			EchoEnabled: a.echo != nil,
			Reflector:   cl.Status(),
			SpectrumHz:  spectrumHz,
		}
		if a.echo != nil {
			resp.EchoPlaying = a.echo.Playing()
		}
		if a.stream != nil {
			resp.StreamOn = true
			resp.Listeners = a.stream.Listeners()
		}
		writeJSON(w, r, http.StatusOK, resp)
	}
	mux.HandleFunc("/audiocheck.json", status)
	mux.HandleFunc("/audiocheck", status)

	control := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
				return
			}
			if readOnly {
				writeJSON(w, r, http.StatusForbidden,
					map[string]any{"error": "AGC control is disabled (read-only)"})
				return
			}
			h(w, r)
		}
	}

	agcSwitch := func(on bool) http.HandlerFunc {
		return control(func(w http.ResponseWriter, r *http.Request) {
			check.SetAgcEnabled(on)
			s := check.Snapshot()
			writeJSON(w, r, http.StatusOK,
				map[string]any{"agc_enabled": s.AgcEnabled, "tg": s.TG})
		})
	}
	mux.HandleFunc("/audiocheck/agc/on", agcSwitch(true))
	mux.HandleFunc("/audiocheck/agc/off", agcSwitch(false))

	mux.HandleFunc("/audiocheck/agc/target", control(
		func(w http.ResponseWriter, r *http.Request) {
			v, err := strconv.ParseFloat(r.URL.Query().Get("dbfs"), 64)
			ok := err == nil && check.SetTargetDbfs(v)
			s := check.Snapshot()
			resp := map[string]any{"tg": s.TG, "target_dbfs": s.TargetDbfs}
			code := http.StatusOK
			if !ok {
				resp["error"] = "target level must be between -36 and -6 dBFS"
				code = http.StatusBadRequest
			}
			writeJSON(w, r, code, resp)
		}))

	// Live audio stream
	mux.HandleFunc("/audiocheck/stream", func(w http.ResponseWriter, r *http.Request) {
		if a.stream == nil {
			http.Error(w, "audio stream is disabled", http.StatusNotFound)
			return
		}
		a.stream.ServeHTTP(w, r)
	})

	mux.HandleFunc("/favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	files := http.FileServer(http.FS(webFS))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			http.Redirect(w, r, "/audiocheck_simple.html", http.StatusFound)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		files.ServeHTTP(w, r)
	})

	return &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}, nil
}
