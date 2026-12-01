// AudioCheck extras shared by audiocheck.html and audiocheck_simple.html:
//   - audio spectrum (data from /audiocheck.json, field "spectrum")
//   - mains hum display (field "hum")
//   - live listening (/audiocheck/stream, raw PCM s16le 16 kHz mono)
//
// A page includes this file and calls AudioCheckExtra.update(data) every
// time it has fetched /audiocheck.json. All elements are optional; only
// the ones present on the page are used:
//   #listenRow #listenBtn #volume #listenState
//   #spectrum (canvas) #spectrumState #humState
(function () {
  "use strict";

  const SAMPLE_RATE = 16000;
  const SPEC_MIN_DB = -90;
  const SPEC_MAX_DB = 0;
  const SPEC_MIN_HZ = 80;
  const SPEC_MAX_HZ = 8000;
  const START_BUFFER = 0.25; // seconds of jitter buffer
  const MAX_LATENCY = 1.0;   // drop audio if we fall this far behind

  const $ = (id) => document.getElementById(id);

  // ------------------------------------------------------------------
  // Live listening
  // ------------------------------------------------------------------

  let audioCtx = null;
  let gainNode = null;
  let abortCtl = null;
  let nextTime = 0;
  let listening = false;

  function setListenState(text, isError) {
    const el = $("listenState");
    if (!el) return;
    el.textContent = text;
    el.style.color = isError ? "#f85149" : "";
  }

  function setListenButton() {
    const btn = $("listenBtn");
    if (!btn) return;
    btn.innerHTML = listening ? "&#9632; Stop" : "&#9654; Listen";
    btn.classList.toggle("playing", listening);
  }

  function volumeValue() {
    const v = $("volume");
    return v ? Number(v.value) / 100 : 1;
  }

  function playChunk(bytes) {
    const n = bytes.length >> 1;
    if (n === 0) return;
    const buffer = audioCtx.createBuffer(1, n, SAMPLE_RATE);
    const ch = buffer.getChannelData(0);
    const dv = new DataView(bytes.buffer, bytes.byteOffset, n * 2);
    for (let i = 0; i < n; i++) {
      ch[i] = dv.getInt16(i * 2, true) / 32768;
    }
    const src = audioCtx.createBufferSource();
    src.buffer = buffer;
    src.connect(gainNode);

    const now = audioCtx.currentTime;
    if (nextTime < now + 0.02 || nextTime > now + MAX_LATENCY) {
      // Start of a transmission (or we fell behind): rebuild the buffer
      nextTime = now + START_BUFFER;
    }
    src.start(nextTime);
    nextTime += buffer.duration;
  }

  async function startListening() {
    if (listening) return;
    try {
      if (!audioCtx) {
        const Ctx = window.AudioContext || window.webkitAudioContext;
        audioCtx = new Ctx();
        gainNode = audioCtx.createGain();
        gainNode.connect(audioCtx.destination);
      }
      // Must happen inside the click handler (browser autoplay rules)
      await audioCtx.resume();
      gainNode.gain.value = volumeValue();
    } catch (e) {
      setListenState("Audio not supported in this browser", true);
      return;
    }

    listening = true;
    nextTime = 0;
    setListenButton();
    setListenState("Connecting …");
    abortCtl = new AbortController();

    try {
      const resp = await fetch("/audiocheck/stream", {
        signal: abortCtl.signal,
        cache: "no-store"
      });
      if (!resp.ok) {
        throw new Error(resp.status === 503
          ? "too many listeners" : "HTTP " + resp.status);
      }
      setListenState("Listening – audio plays when someone transmits");

      const reader = resp.body.getReader();
      let leftover = null;
      for (;;) {
        const { value, done } = await reader.read();
        if (done) break;
        let bytes = value;
        if (leftover) {
          const joined = new Uint8Array(leftover.length + bytes.length);
          joined.set(leftover);
          joined.set(bytes, leftover.length);
          bytes = joined;
          leftover = null;
        }
        if (bytes.length & 1) {
          leftover = bytes.slice(bytes.length - 1);
          bytes = bytes.subarray(0, bytes.length - 1);
        }
        playChunk(bytes);
      }
      if (listening) throw new Error("stream ended");
    } catch (e) {
      if (e.name !== "AbortError") {
        setListenState("Audio stopped: " + e.message, true);
      }
    } finally {
      listening = false;
      setListenButton();
    }
  }

  function stopListening() {
    listening = false;
    if (abortCtl) abortCtl.abort();
    abortCtl = null;
    setListenButton();
    setListenState("Audio is off");
  }

  // ------------------------------------------------------------------
  // Spectrum
  // ------------------------------------------------------------------

  function xForHz(hz, w) {
    const lo = Math.log(SPEC_MIN_HZ);
    const hi = Math.log(SPEC_MAX_HZ);
    return (Math.log(hz) - lo) / (hi - lo) * w;
  }

  function yForDb(db, h) {
    const v = Math.max(SPEC_MIN_DB, Math.min(SPEC_MAX_DB, db));
    return (SPEC_MAX_DB - v) / (SPEC_MAX_DB - SPEC_MIN_DB) * h;
  }

  function barColor(db) {
    if (db >= -6) return "#f85149";
    if (db >= -12) return "#d29922";
    return "#3fb950";
  }

  function drawSpectrum(data) {
    const canvas = $("spectrum");
    if (!canvas || !canvas.getContext) return;

    const dpr = window.devicePixelRatio || 1;
    const cssW = canvas.clientWidth;
    const cssH = canvas.clientHeight;
    if (cssW === 0 || cssH === 0) return;
    if (canvas.width !== Math.round(cssW * dpr) ||
        canvas.height !== Math.round(cssH * dpr)) {
      canvas.width = Math.round(cssW * dpr);
      canvas.height = Math.round(cssH * dpr);
    }
    const g = canvas.getContext("2d");
    g.setTransform(dpr, 0, 0, dpr, 0, 0);
    g.clearRect(0, 0, cssW, cssH);

    const left = 34, bottom = 18, top = 9, right = 4;
    const w = cssW - left - right;
    const h = cssH - top - bottom;

    // Grid and labels
    g.font = "11px Arial, sans-serif";
    g.fillStyle = "#8b949e";
    g.strokeStyle = "#30363d";
    g.lineWidth = 1;
    g.textAlign = "right";
    g.textBaseline = "middle";
    for (let db = SPEC_MAX_DB; db >= SPEC_MIN_DB; db -= 15) {
      const y = top + yForDb(db, h);
      g.beginPath();
      g.moveTo(left, Math.round(y) + 0.5);
      g.lineTo(left + w, Math.round(y) + 0.5);
      g.stroke();
      g.fillText(String(db), left - 5, y);
    }
    g.textAlign = "center";
    g.textBaseline = "top";
    for (const hz of [100, 200, 500, 1000, 2000, 4000, 8000]) {
      const x = left + xForHz(hz, w);
      g.beginPath();
      g.moveTo(Math.round(x) + 0.5, top);
      g.lineTo(Math.round(x) + 0.5, top + h);
      g.stroke();
      const label = hz >= 1000 ? (hz / 1000) + "k" : String(hz);
      g.fillText(label, Math.min(x, left + w - 8), top + h + 4);
    }

    const levels = data.spectrum || [];
    const freqs = data.spectrum_hz || [];
    if (levels.length === 0 || levels.length !== freqs.length) return;

    // Bars: band edges are the geometric mean between centre frequencies
    g.globalAlpha = data.active ? 1 : 0.45;
    for (let i = 0; i < levels.length; i++) {
      const loHz = i === 0
        ? freqs[0] * freqs[0] / Math.sqrt(freqs[0] * freqs[1])
        : Math.sqrt(freqs[i - 1] * freqs[i]);
      const hiHz = i === levels.length - 1
        ? SPEC_MAX_HZ
        : Math.sqrt(freqs[i] * freqs[i + 1]);
      const x0 = left + xForHz(Math.max(loHz, SPEC_MIN_HZ), w);
      const x1 = left + xForHz(Math.min(hiHz, SPEC_MAX_HZ), w);
      const y = top + yForDb(levels[i], h);
      g.fillStyle = barColor(levels[i]);
      g.fillRect(x0 + 0.5, y, Math.max(1, x1 - x0 - 1), top + h - y);
    }
    g.globalAlpha = 1;

    // Hum markers: red dashed line and triangle at every detected harmonic
    const hum = data.hum;
    if (hum && hum.enabled && hum.harmonics) {
      g.strokeStyle = "#ff7b72";
      g.fillStyle = "#ff7b72";
      g.lineWidth = 2;
      g.setLineDash([4, 3]);
      for (const hm of hum.harmonics) {
        if (!hm.present || hm.hz < SPEC_MIN_HZ) continue;
        const x = Math.round(left + xForHz(hm.hz, w));
        g.beginPath();
        g.moveTo(x, top);
        g.lineTo(x, top + h);
        g.stroke();
        g.beginPath();
        g.moveTo(x - 5, top - 8);
        g.lineTo(x + 5, top - 8);
        g.lineTo(x, top - 1);
        g.closePath();
        g.fill();
      }
      g.setLineDash([]);
      g.lineWidth = 1;
    }

    const state = $("spectrumState");
    if (state) {
      const hasData = levels.some((v) => v > -99);
      state.textContent = data.active
        ? "live (input)"
        : (hasData ? "last transmission" : "waiting");
    }
  }

  // ------------------------------------------------------------------
  // Mains hum
  // ------------------------------------------------------------------

  function hzList(list) {
    return list.map((hz) => hz + " Hz").join(", ");
  }

  function showHum(data) {
    const el = $("humState");
    if (!el) return;
    const hum = data.hum;
    if (!hum || !hum.enabled) {
      el.style.display = "none";
      return;
    }
    el.style.display = "";
    const mains = hum.mains_hz + " Hz";
    let text, cls;

    if (data.active) {
      if (!hum.analysed) {
        text = "Mains hum (" + mains + "): analysing …";
        cls = "";
      } else if (hum.detected) {
        const present = hum.harmonics.filter((h) => h.present).map((h) => h.hz);
        text = "Mains hum detected: " + hum.level_dbfs.toFixed(0) +
          " dBFS at " + hzList(present);
        cls = "bad";
      } else {
        text = "No mains hum (" + mains + ")";
        cls = "good";
      }
    } else if (hum.detected_in_tx) {
      text = "Hum in last transmission: max " +
        hum.max_level_dbfs.toFixed(0) + " dBFS at " +
        hzList(hum.present_in_tx_hz);
      cls = "bad";
    } else if (hum.analysed) {
      text = "No mains hum in last transmission";
      cls = "good";
    } else {
      text = "Mains hum (" + mains + "): transmit at least 2 s to check";
      cls = "";
    }

    el.textContent = text;
    el.className = "hum-state" + (cls ? " " + cls : "");
  }

  // ------------------------------------------------------------------

  // The advanced page shows a status line below the AGC controls. Keep it
  // up to date with the reflector connection, unless it currently shows
  // the result of an AGC command.
  let shownStatus = null;
  function showConnection(data) {
    const el = $("agcMessage");
    if (!el || !data.reflector) return;
    const text = el.textContent.trim();
    if (text !== "Waiting for reflector connection." && text !== shownStatus) {
      return; // AGC command result is shown
    }
    const r = data.reflector;
    const status = r.connected
      ? "Connected to reflector " + r.host + " as " + r.callsign + "."
      : "Not connected to reflector" + (r.last_error ? ": " + r.last_error : ".");
    el.textContent = status;
    el.style.color = r.connected ? "" : "#f85149";
    shownStatus = status;
  }

  let lastData = null;

  function update(data) {
    lastData = data;
    const row = $("listenRow");
    if (row) row.style.display = data.stream_enabled === false ? "none" : "";
    drawSpectrum(data);
    showHum(data);
    showConnection(data);
  }

  function init() {
    const btn = $("listenBtn");
    if (btn) {
      btn.addEventListener("click", () => {
        if (listening) stopListening(); else startListening();
      });
    }
    const vol = $("volume");
    if (vol) {
      try {
        const saved = localStorage.getItem("audiocheck.volume");
        if (saved !== null) vol.value = saved;
      } catch (e) { /* storage not available */ }
      vol.addEventListener("input", () => {
        if (gainNode) gainNode.gain.value = volumeValue();
        try { localStorage.setItem("audiocheck.volume", vol.value); }
        catch (e) { /* ignore */ }
      });
    }
    window.addEventListener("resize", () => {
      if (lastData) drawSpectrum(lastData);
    });
    setListenButton();
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", init);
  } else {
    init();
  }

  window.AudioCheckExtra = { update };
})();
