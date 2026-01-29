// ============================================================================
// CamGo
// ============================================================================
//
// Application:   CamGo
// Version:       1.0.0
// Author:        R. Seaverns (K0NxT3D)
// Author URL:    http://www.seaverns.com/
// GitHub:        https://github.com/K0nxt3d/
// License:       MIT
//
// Description:
// ----------------------------------------------------------------------------
// CamGo is a single-file, standalone Go application that provides local access
// to USB and built-in webcams through a lightweight web-based interface.
// The application is designed to remain idle by default and only engages
// camera hardware when explicitly instructed by the user.
//
// CamGo acts as a controller and process coordinator rather than a camera
// driver itself. All video capture, snapshot, and recording operations are
// delegated to FFmpeg, while Go manages process lifecycle, state tracking,
// and the user interface.
//
// The application is intended for local, trusted environments and does not
// expose authentication or remote access by default.
//
// ----------------------------------------------------------------------------
// Core Capabilities:
// ----------------------------------------------------------------------------
// • Enumerate available video devices (e.g. /dev/video*)
// • Select active capture device at runtime
// • Capture single-frame snapshots to disk
// • Record video sessions to disk
// • Optional live monitoring via snapshot polling
// • Clear visual status indicators reflecting runtime state
//
// ----------------------------------------------------------------------------
// Runtime Model:
// ----------------------------------------------------------------------------
// CamGo operates under a strict, predictable state model:
//
//   • Idle:
//     - No camera device is engaged
//     - No background processes are running
//
//   • Monitoring:
//     - Single-frame snapshots are captured at intervals
//     - The camera device is released immediately after each frame
//     - Monitoring never blocks recording
//
//   • Recording:
//     - A single FFmpeg process is launched and retained
//     - The camera device is locked exclusively for the duration
//     - Recording duration is tracked in real time
//
// At no point does CamGo automatically start monitoring or recording.
// All camera interaction is user-driven.
//
// ----------------------------------------------------------------------------
// User Interface:
// ----------------------------------------------------------------------------
// The web interface is served from the same process and requires no external
// assets. Visual state is communicated through a compact status pill:
//
//   • Green  — Ready / idle, device available
//   • Red    — Recording in progress (with subtle pulse)
//   • Yellow — Warning or unavailable state
//
// The interface is intentionally minimal and avoids dynamic styling logic.
// JavaScript is responsible only for state mapping, not presentation rules.
//
// ----------------------------------------------------------------------------
// Design Principles:
// ----------------------------------------------------------------------------
// • Single-file deployment
// • No hidden background activity
// • Explicit user control over hardware access
// • Clear, observable runtime state
// • Minimal dependencies
// • Predictable failure modes
//
// ----------------------------------------------------------------------------
// Dependencies:
// ----------------------------------------------------------------------------
// • Go (standard library only)
// • FFmpeg (external binary, required at runtime)
//
// ----------------------------------------------------------------------------
// Notes:
// ----------------------------------------------------------------------------
// This application is designed to be extended conservatively. New features
// should preserve the existing state model and avoid introducing implicit
// camera access, background threads, or ambiguous runtime behavior.
//
// ============================================================================



package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	APP_TITLE       = "CamGo"
	APP_VERSION     = "1.0.0"
    APP_SUB_VERSION = "[BETA]"
)

var (
	port     = flag.Int("port", 8080, "Web UI port")
	device   = flag.String("device", "", "Default webcam device (e.g. /dev/video2). If empty, first detected device is used.")
	outDir   = flag.String("out", "recordings", "Output directory")
	headless = flag.Bool("headless", false, "Do not auto-open browser")

	stateMu sync.Mutex
	state   = &AppState{}
)

type AppState struct {
	Device        string
	RecordCmd     *exec.Cmd
	RecordStarted time.Time
}

func main() {
	flag.Parse()

	if err := os.MkdirAll(*outDir, 0755); err != nil {
		log.Fatal(err)
	}

	devs := listVideoDevices()
	if *device != "" {
		state.Device = *device
	} else if len(devs) > 0 {
		state.Device = devs[0]
	} else {
		state.Device = ""
	}

	http.HandleFunc("/", uiHandler)

	http.HandleFunc("/api/devices", devicesHandler)
	http.HandleFunc("/api/device/get", deviceGetHandler)
	http.HandleFunc("/api/device/set", deviceSetHandler)

	http.HandleFunc("/api/frame", frameHandler)
	http.HandleFunc("/api/snap", snapHandler)
	http.HandleFunc("/api/record/start", recordStart)
	http.HandleFunc("/api/record/stop", recordStop)
	http.HandleFunc("/api/status", statusHandler)

	addr := fmt.Sprintf(":%d", *port)
	log.Printf("%s %s listening on %s", APP_TITLE, APP_VERSION, addr)

	if !*headless {
		go openBrowser(fmt.Sprintf("http://localhost:%d", *port))
	}

	log.Fatal(http.ListenAndServe(addr, nil))
}

/* =========================
   DEVICE DISCOVERY
========================= */

func listVideoDevices() []string {
	matches, _ := filepath.Glob("/dev/video*")
	var devs []string
	for _, m := range matches {
		if _, err := os.Stat(m); err == nil {
			devs = append(devs, m)
		}
	}
	sort.Strings(devs)
	return devs
}

func friendlyDeviceName(dev string) string {
	if dev == "" {
		return ""
	}
	base := filepath.Base(dev)
	if base == "video0" {
		return "Built-in Camera (" + dev + ")"
	}
	return "USB Camera (" + dev + ")"
}

func devicesHandler(w http.ResponseWriter, r *http.Request) {
	devs := listVideoDevices()
	out := []map[string]string{}
	for _, d := range devs {
		out = append(out, map[string]string{
			"id":   d,
			"name": friendlyDeviceName(d),
		})
	}
	writeJSON(w, map[string]any{"devices": out})
}

func deviceGetHandler(w http.ResponseWriter, r *http.Request) {
	stateMu.Lock()
	d := state.Device
	busy := state.RecordCmd != nil
	stateMu.Unlock()

	writeJSON(w, map[string]any{
		"device": d,
		"busy":   busy,
	})
}

func deviceSetHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}

	var body struct {
		Device string `json:"device"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}

	body.Device = strings.TrimSpace(body.Device)
	if body.Device == "" {
		http.Error(w, "device required", http.StatusBadRequest)
		return
	}
	if _, err := os.Stat(body.Device); err != nil {
		http.Error(w, "device not found", http.StatusBadRequest)
		return
	}

	stateMu.Lock()
	if state.RecordCmd != nil {
		stateMu.Unlock()
		http.Error(w, "busy recording", http.StatusConflict)
		return
	}
	state.Device = body.Device
	stateMu.Unlock()

	writeJSON(w, map[string]any{"ok": true})
}

/* =========================
   FRAME
========================= */

func frameHandler(w http.ResponseWriter, r *http.Request) {
	stateMu.Lock()
	d := state.Device
	rec := state.RecordCmd != nil
	stateMu.Unlock()

	if rec {
		http.Error(w, "busy recording", http.StatusConflict)
		return
	}
	if d == "" {
		http.Error(w, "no device selected", http.StatusBadRequest)
		return
	}

	cmd := exec.Command(
		"ffmpeg",
		"-hide_banner", "-loglevel", "error",
		"-f", "v4l2", "-i", d,
		"-frames:v", "1",
		"-f", "mjpeg", "pipe:1",
	)

	out, err := cmd.Output()
	if err != nil || len(out) == 0 {
		http.Error(w, "capture failed", http.StatusServiceUnavailable)
		return
	}

	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(out)
}

/* =========================
   SNAPSHOT
========================= */

func snapHandler(w http.ResponseWriter, r *http.Request) {
	stateMu.Lock()
	d := state.Device
	rec := state.RecordCmd != nil
	stateMu.Unlock()

	if rec {
		http.Error(w, "busy recording", http.StatusConflict)
		return
	}
	if d == "" {
		http.Error(w, "no device selected", http.StatusBadRequest)
		return
	}

	name := "snap_" + time.Now().Format("20060102_150405") + ".jpg"
	path := filepath.Join(*outDir, name)

	cmd := exec.Command(
		"ffmpeg",
		"-hide_banner", "-loglevel", "error",
		"-f", "v4l2", "-i", d,
		"-frames:v", "1", path,
	)

	if err := cmd.Run(); err != nil {
		http.Error(w, "snapshot failed", http.StatusServiceUnavailable)
		return
	}

	writeJSON(w, map[string]any{"file": path})
}

/* =========================
   RECORDING
========================= */

func recordStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}

	stateMu.Lock()
	defer stateMu.Unlock()

	if state.RecordCmd != nil {
		http.Error(w, "already recording", http.StatusConflict)
		return
	}
	if state.Device == "" {
		http.Error(w, "no device selected", http.StatusBadRequest)
		return
	}

	name := "video_" + time.Now().Format("20060102_150405") + ".mp4"
	path := filepath.Join(*outDir, name)

	cmd := exec.Command(
		"ffmpeg",
		"-hide_banner", "-loglevel", "error",
		"-f", "v4l2", "-i", state.Device,
		path,
	)
	cmd.Stderr = os.Stderr

	if err := cmd.Start(); err != nil {
		http.Error(w, "failed to start recording", http.StatusServiceUnavailable)
		return
	}

	state.RecordCmd = cmd
	state.RecordStarted = time.Now()

	writeJSON(w, map[string]any{"file": path})
}

func recordStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}

	stateMu.Lock()
	cmd := state.RecordCmd
	state.RecordCmd = nil
	state.RecordStarted = time.Time{}
	stateMu.Unlock()

	if cmd == nil || cmd.Process == nil {
		http.Error(w, "not recording", http.StatusBadRequest)
		return
	}

	_ = cmd.Process.Signal(os.Interrupt)
	writeJSON(w, map[string]any{"ok": true})
}

/* =========================
   STATUS
========================= */

func statusHandler(w http.ResponseWriter, r *http.Request) {
	stateMu.Lock()
	defer stateMu.Unlock()

	elapsed := ""
	if state.RecordCmd != nil && !state.RecordStarted.IsZero() {
		sec := int(time.Since(state.RecordStarted).Seconds())
		elapsed = fmt.Sprintf("%02d:%02d", sec/60, sec%60)
	}

	writeJSON(w, map[string]any{
		"device":    friendlyDeviceName(state.Device),
		"recording": state.RecordCmd != nil,
		"elapsed":   elapsed,
		"outDir":    *outDir,
	})
}

/* =========================
   UI
========================= */

func uiHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")

	w.Write([]byte(`<!doctype html>
<html>
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<link href="https://fonts.googleapis.com/css2?family=Oswald:wght@400;900&display=swap" rel="stylesheet">
<link href="https://fonts.googleapis.com/css2?family=Orbitron:wght@400;900&display=swap" rel="stylesheet">
<title>` + APP_TITLE + `</title>
<style>
:root{
	--bg:#0c0c0c;
	--panel:#111;
	--text:#e6e6e6;
	--muted:#a6a6a6;
	--ok:#2aa198;
	--warn:#e0b454;
	--danger:#d9534f;
	--btn:#1a1a1a;
	--border:#222;
}
body {
  margin: 0;
  background: var(--bg);
  color: var(--text);
  font-family: system-ui, -apple-system, Segoe UI, Roboto, Ubuntu,
               Cantarell, Noto Sans, sans-serif;
}

.wrap {
  max-width: 980px;
  margin: 0 auto;
  padding: 18px;
}

.title {
  font-family: Orbitron;
  font-size: 28px;
  font-weight: 900;
  color: #990000;
}

.hdr {
  display: flex;
  gap: 12px;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
}

.card {
  background: var(--panel);
  border: 1px solid var(--border);
  border-radius: 12px;
  padding: 14px;
  margin-top: 12px;
}

.row {
  display: flex;
  gap: 12px;
  flex-wrap: wrap;
  align-items: center;
}

label {
  color: var(--muted);
  font-size: 14px;
}

select {
  background: #0f0f0f;
  color: var(--text);
  border: 1px solid var(--border);
  border-radius: 10px;
  padding: 10px;
}

button {
  background: var(--btn);
  color: var(--text);
  border: 1px solid var(--border);
  border-radius: 12px;
  padding: 10px 14px;
  cursor: pointer;
}

button.primary {
  border-color: rgba(42, 161, 152, 0.5);
}

button.danger {
  border-color: rgba(217, 83, 79, 0.55);
}

.pill {
  padding: 6px 12px;
  border-radius: 999px;
  border: 1px solid var(--border);
  font-size: 13px;
  transition: .2s;
}

.pill.ok {
  color: var(--ok);
  background: rgba(42, 161, 152, 0.08);
}

.pill.rec {
  color: var(--danger);
  background: rgba(217, 83, 79, 0.12);
  animation: pulse 2s infinite;
}

.pill.warn {
  color: var(--warn);
  background: rgba(224, 180, 84, 0.12);
}

@keyframes pulse {
  0% {
    box-shadow: 0 0 0 0 rgba(217, 83, 79, 0.35);
  }
  70% {
    box-shadow: 0 0 0 8px rgba(217, 83, 79, 0);
  }
  100% {
    box-shadow: 0 0 0 0 rgba(217, 83, 79, 0);
  }
}

.preview {
  width: 100%;
  max-width: 960px;
  background: #070707;
  border: 1px solid var(--border);
  border-radius: 14px;
  display: flex;
  align-items: center;
  justify-content: center;
  overflow: hidden;
}

.preview img {
  width: 100%;
  height: auto;
}

.small {
  font-size: 13px;
  color: var(--muted);
}

.camoji {
  padding-botton: 5px;
}
.flip-emoji{
  display:inline-block;
  transform:scaleX(-1);
}

footer {
  text-align: center;
  letter-spacing: 4px;
  margin: 18px 0;
}

</style>
</head>
<body>
<div class="wrap">
	<div class="hdr">
		<div>
			<div class="title">` + APP_TITLE + ` 🛰️</div>
            <!-- EMOJIS 🛰️ 🎥 🕵️ -->
			<!-- <div class="title">🎥 ` + APP_TITLE + `<span class="flip-emoji">&nbsp;&nbsp;🎥</span></div> -->
			<div class="small">Idle by default. Select device, then monitor/record when you choose.</div>
		</div>
		<div class="pill" id="statusPill">Status…</div>
	</div>

	<div class="card">
		<div class="row">
			<div style="flex:1;min-width:240px;">
				<label>Video Device</label><br>
				<select id="devSelect" style="width:100%;"></select>
			</div>
			<div>
				<label>Live Monitor</label><br>
				<button class="primary" id="monStart">Start</button>
				<button id="monStop">Stop</button>
			</div>
			<div>
				<label>Capture</label><br>
				<button class="primary" id="snapBtn">Snapshot</button>
			</div>
			<div>
				<label>Recording</label><br>
				<button class="primary" id="recStart">Start</button>
				<button class="danger" id="recStop">Stop</button>
			</div>
		</div>
	</div>

	<div class="card">
		<div class="preview">
			<img id="previewImg" alt="Live monitor" />
		</div>
	</div>

	<div class="card">
		<div class="small" id="logBox">Log: ready.</div>
	</div>
</div>

<footer>`))

	w.Write([]byte(APP_TITLE + " v" + APP_VERSION + " " + APP_SUB_VERSION))

	w.Write([]byte(`</footer>

<script>
let monitorTimer=null;

function setPill(state,text){
	const p=document.getElementById('statusPill');
	p.className='pill '+state;
	p.textContent=text;
}

async function refreshStatus(){
	try{
		const r=await fetch('/api/status');
		const s=await r.json();
		if(s.recording){
			setPill('rec','REC • '+(s.elapsed||'00:00'));
		}else if(!s.device){
			setPill('warn','No device');
		}else{
			setPill('ok','Ready • '+s.device);
		}
	}catch(e){
		setPill('warn','Status error');
	}
}

async function loadDevices(){
	const r=await fetch('/api/devices');
	const j=await r.json();
	const sel=document.getElementById('devSelect');
	sel.innerHTML='';
	(j.devices||[]).forEach(d=>{
		const o=document.createElement('option');
		o.value=d.id;
		o.textContent=d.name;
		sel.appendChild(o);
	});
	const cur=await fetch('/api/device/get').then(r=>r.json());
	if(cur.device) sel.value=cur.device;
}

function startMonitor(){
	if(monitorTimer) return;
	const img=document.getElementById('previewImg');
	monitorTimer=setInterval(async()=>{
		const r=await fetch('/api/frame?cb='+Date.now());
		if(!r.ok) return;
		const b=await r.blob();
		img.src=URL.createObjectURL(b);
	},500);
}

function stopMonitor(){
	if(monitorTimer){clearInterval(monitorTimer);monitorTimer=null;}
}

async function snap(){await fetch('/api/snap');}
async function recStart(){await fetch('/api/record/start',{method:'POST'});refreshStatus();}
async function recStop(){await fetch('/api/record/stop',{method:'POST'});refreshStatus();}

document.getElementById('monStart').onclick=startMonitor;
document.getElementById('monStop').onclick=stopMonitor;
document.getElementById('snapBtn').onclick=snap;
document.getElementById('recStart').onclick=recStart;
document.getElementById('recStop').onclick=recStop;
document.getElementById('devSelect').onchange=e=>fetch('/api/device/set',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({device:e.target.value})}).then(refreshStatus);

loadDevices();refreshStatus();setInterval(refreshStatus,1000);
</script>
</body>
</html>`))
}

/* =========================
   UTIL
========================= */

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "linux":
		cmd = exec.Command("xdg-open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		return
	}
	_ = cmd.Start()
}

