// ============================================================================
// CamGo — CLI-Controlled Imaging System (View-Only HTTP)
// ============================================================================
//
// Application:   CamGo
// File:          camgo-cli.go
// Version:       2.0.0
// Author:        Rob Seaverns (K0NxT3D)
// License:       MIT
//
// Description:
// ----------------------------------------------------------------------------
// CamGo is a CLI-driven imaging controller designed for non-interactive
// environments such as satellite, payload, or remote autonomous systems.
//
// All camera control (snapshot, recording, timing) is performed exclusively
// via command-line invocation.
//
// An embedded HTTP server is provided strictly for passive camera viewing.
// No UI controls, APIs, or remote commands are exposed.
//
// ----------------------------------------------------------------------------
// Control Model:
// ----------------------------------------------------------------------------
// • CLI issues commands
// • FFmpeg performs capture
// • HTTP server streams view-only frames
// • No runtime interaction
// • No implicit behavior
//
// ----------------------------------------------------------------------------
// CLI Commands:
// ----------------------------------------------------------------------------
//   -s              Capture snapshot
//   -r              Record video
//   -t <seconds>    Recording duration in seconds
//   -T <minutes>    Recording duration in minutes
//   -device <path>  Video device (auto-detect if omitted)
//   -out <dir>      Output directory
//   -port <port>    HTTP view port
//   -headless       Do not open browser
//   -v              Version
//   -h              Help
//
// ----------------------------------------------------------------------------
// Dependencies:
// ----------------------------------------------------------------------------
// • Go (standard library only)
// • FFmpeg (required at runtime)
//
// ============================================================================

package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"time"
)

const (
	APP_NAME    = "CamGo"
	APP_VERSION = "2.0.0"
)

var (
	flagSnap   = flag.Bool("s", false, "Take snapshot")
	flagRec    = flag.Bool("r", false, "Record video")
	flagSec    = flag.Int("t", 0, "Recording time in seconds")
	flagMin    = flag.Int("T", 0, "Recording time in minutes")
	flagDevice = flag.String("device", "", "Video device (e.g. /dev/video0)")
	flagOut    = flag.String("out", "recordings", "Output directory")
	flagPort   = flag.Int("port", 8080, "HTTP view port")
	flagHead   = flag.Bool("headless", false, "Do not open browser")
	flagVer    = flag.Bool("v", false, "Show version")
	flagHelp   = flag.Bool("h", false, "Show help")

	activeDevice string
)

/* =========================
   MAIN
========================= */

func main() {
	flag.Parse()

	if *flagHelp {
		printHelp()
		return
	}

	if *flagVer {
		fmt.Printf("%s v%s\n", APP_NAME, APP_VERSION)
		return
	}

	if err := os.MkdirAll(*flagOut, 0755); err != nil {
		log.Fatal(err)
	}

	activeDevice = resolveDevice(*flagDevice)
	if activeDevice == "" {
		log.Fatal("No video device found")
	}

	// Execute CLI command(s)
	if *flagSnap {
		runSnapshot()
	}

	if *flagRec {
		runRecording()
	}

	// Start view-only HTTP server
	go startHTTP()

	if !*flagHead {
		openBrowser(fmt.Sprintf("http://localhost:%d", *flagPort))
	}

	select {} // persistent process
}

/* =========================
   DEVICE RESOLUTION
========================= */

func resolveDevice(explicit string) string {
	if explicit != "" {
		if _, err := os.Stat(explicit); err == nil {
			return explicit
		}
		log.Fatalf("Device not found: %s", explicit)
	}

	devs, _ := filepath.Glob("/dev/video*")
	sort.Strings(devs)
	if len(devs) > 0 {
		return devs[0]
	}
	return ""
}

/* =========================
   SNAPSHOT
========================= */

func runSnapshot() {
	name := "snap_" + time.Now().Format("20060102_150405") + ".jpg"
	path := filepath.Join(*flagOut, name)

	cmd := exec.Command(
		"ffmpeg",
		"-hide_banner", "-loglevel", "error",
		"-f", "v4l2",
		"-i", activeDevice,
		"-frames:v", "1",
		path,
	)

	if err := cmd.Run(); err != nil {
		log.Fatal("Snapshot failed:", err)
	}

	log.Println("Snapshot saved:", path)
}

/* =========================
   RECORDING
========================= */

func runRecording() {
	if *flagSec > 0 && *flagMin > 0 {
		log.Fatal("Use either -t or -T, not both")
	}

	var duration int
	if *flagSec > 0 {
		duration = *flagSec
	} else if *flagMin > 0 {
		duration = *flagMin * 60
	} else {
		log.Fatal("Recording requires -t or -T")
	}

	name := "video_" + time.Now().Format("20060102_150405") + ".mp4"
	path := filepath.Join(*flagOut, name)

	cmd := exec.Command(
		"ffmpeg",
		"-hide_banner", "-loglevel", "error",
		"-f", "v4l2",
		"-i", activeDevice,
		"-t", fmt.Sprintf("%d", duration),
		path,
	)

	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	log.Printf("Recording %d seconds → %s\n", duration, path)

	if err := cmd.Run(); err != nil {
		log.Fatal("Recording failed:", err)
	}

	log.Println("Recording complete")
}

/* =========================
   HTTP VIEW-ONLY SERVER
========================= */

func startHTTP() {
	http.HandleFunc("/", viewHandler)
	addr := fmt.Sprintf(":%d", *flagPort)
	log.Printf("View server listening on %s", addr)
	log.Fatal(http.ListenAndServe(addr, nil))
}

func viewHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "no-store")

	cmd := exec.Command(
		"ffmpeg",
		"-hide_banner", "-loglevel", "error",
		"-f", "v4l2",
		"-i", activeDevice,
		"-frames:v", "1",
		"-f", "mjpeg",
		"pipe:1",
	)

	out, err := cmd.Output()
	if err != nil {
		http.Error(w, "capture error", http.StatusServiceUnavailable)
		return
	}

	w.Write(out)
}

/* =========================
   UTIL
========================= */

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

func printHelp() {
	fmt.Printf(`
%s v%s

CLI Commands:
  -s              Take snapshot
  -r              Record video
  -t <sec>        Duration in seconds
  -T <min>        Duration in minutes

Options:
  -device <path>  Video device
  -out <dir>      Output directory
  -port <port>    HTTP view port
  -headless       Do not open browser
  -v              Version
  -h              Help

Notes:
  • CLI is the only control interface
  • HTTP server is view-only
  • No remote control surface exists
  • Designed for autonomous imaging systems
`, APP_NAME, APP_VERSION)
}

