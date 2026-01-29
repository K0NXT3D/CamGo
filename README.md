# CamGo CLI — Autonomous Imaging Controller

CamGo is a **CLI-controlled imaging system** designed for autonomous, 
emote, and non-interactive environments such as satellites, payload cameras,
and unattended ground systems.

All camera control is performed explicitly via command-line invocation.  
An embedded HTTP server provides a **view-only camera feed** for monitoring purposes.

This is **not a user-facing application**. It is an operational imaging tool.

######################################################################################
## Features
######################################################################################
- CLI-only control (no interactive UI)
- Snapshot and timed video capture
- View-only HTTP camera feed
- FFmpeg-based capture engine
- Deterministic behavior suitable for automation
- Single binary deployment
- Safe for headless and remote environments

######################################################################################
## Command Overview
####################################################
|     Command      |        Description            |
|------------------|-------------------------------|
| `-s`             | Capture snapshot              |
| `-r`             | Record video                  |
| `-t <sec>`       | Recording duration in seconds |
| `-T <min>`       | Recording duration in minutes |
| `-device <path>` | Video device                  |
| `-out <dir>`     | Output directory              |
| `-port <port>`   | HTTP view port                |
| `-headless`      | Disable browser launch        |
| `-v`             | Version                       |
| `-h`             | Help                          |
|------------------|-------------------------------|
######################################################################################
## Basic Usage
######################################################################################

./camgo-cli -s
./camgo-cli -r -t 30
./camgo-cli -r -T 2
./camgo-cli -headless
./camgo-cli -s -device /dev/video2 -out /path/to/output_dir


######################################################################################
## Operational Model
######################################################################################
- CLI is the only control interface
- HTTP server is view-only
- No remote commands are accepted
- No implicit background capture
- One capture operation per invocation
- Designed for autonomous or scripted execution

######################################################################################
## Flight Operations Checklist
######################################################################################
### Pre-Deployment

- [ ] FFmpeg installed and verified
- [ ] Camera device enumerates (`/dev/video*`)
- [ ] Storage volume mounted and writable
- [ ] System clock synchronized
- [ ] Power budget validated
- [ ] Snapshot test successful
- [ ] Recording test successful

######################################################################################
### Activation Sequence
######################################################################################

./camgo-cli -headless

######################################################################################
### Imaging Operations
######################################################################################

./camgo-cli -s -headless
./camgo-cli -r -T 2 -headless

######################################################################################
### Post-Capture Verification
######################################################################################
- [ ] Output files created
- [ ] File sizes non-zero
- [ ] Timestamps valid
- [ ] Storage capacity within limits
- [ ] No orphaned FFmpeg processes

######################################################################################
## Fault Recovery
######################################################################################
- Terminate CamGo process if device lock detected
- Re-enumerate `/dev/video*`
- Restart CamGo
- Re-run snapshot test

######################################################################################
## Automation Examples
######################################################################################
### Cron — Snapshot Every 10 Minutes
######################################################################################

*/10 * * * * /usr/local/bin/camgo -s -out /data/images -headless

### Cron — Hourly Video Capture (60 seconds)

0 * * * * /usr/local/bin/camgo -r -t 60 -out /data/video -headless

######################################################################################
## systemd — Persistent View Server
######################################################################################

ini
[Unit]
Description=CamGo View Server
After=network.target

[Service]
ExecStart=/usr/local/bin/camgo -headless
Restart=always
User=camgo

[Install]
WantedBy=multi-user.target


######################################################################################
## systemd Timer — Scheduled Snapshot
######################################################################################

ini
[Service]
ExecStart=/usr/local/bin/camgo-cli -s -out /data/images -headless


ini
[Timer]
OnCalendar=*:0/15
Persistent=true

[Install]
WantedBy=timers.target


######################################################################################
## View-Only HTTP Camera Feed
######################################################################################

http://<host>:<port>/

curl http://localhost:8080/ --output frame.jpg

ffmpeg -f mjpeg -i http://localhost:8080/ -vf fps=5 view.mp4


######################################################################################
## Security Posture
######################################################################################

- View-only endpoint
- No control surfaces over HTTP
- No authentication layer by design
- Safe for isolated or segmented networks

######################################################################################
## Summary
######################################################################################

CamGo is designed for deterministic imaging:

- One-way control
- Explicit execution
- Passive monitoring
- Automation-first
