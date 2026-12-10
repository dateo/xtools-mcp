/*
 * Copyright (c) 2026 Noah Zeumer
 *
 * Project: xtools-mcp
 * Created: 2026-12-07
 * Updated: 2026-12-07
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 *
 * SPDX-License-Identifier: Apache-2.0
 */

package main

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/danielpaulus/go-ios/ios/hid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	buildTimeout = 45 * time.Minute
	// installTimeout bounds `xtool install` after a build in run.
	installTimeout = 15 * time.Minute
	deviceTimeout  = 2 * time.Minute
	maxErrors      = 60
	tailLines      = 60
	maxLogSeconds  = 120
	maxLogBytes    = 64 << 10
)

// Server holds the configuration and allows one xtool job at a time: two
// builds of the same package would fight over .build.
type Server struct {
	cfg   *Config
	phone phone // nil: device control is off
	// insp reads crash reports and app containers; it needs no device control.
	insp   inspector
	leases *leases
	// screens are the screen sizes in pixels, per device, from the last
	// screenshot: tap and swipe take coordinates in them.
	screens sync.Map // udid -> image.Point
	// settle is how long tap, swipe and press_button wait after acting,
	// so a screenshot right after shows the result, not the animation.
	settle time.Duration
	job    sync.Mutex
	busy   atomic.Value // string: what runs now

	ascOnce sync.Once
	ascC    *ascClient
	ascErr  error
}

func newServer(cfg *Config) *Server {
	s := &Server{cfg: cfg, settle: 500 * time.Millisecond, leases: newLeases(5 * time.Minute)}
	if cfg.DeviceControl != nil {
		g := newGoIOS(cfg.DeviceControl)
		s.phone, s.insp = g, g
		s.leases = newLeases(time.Duration(cfg.DeviceControl.LeaseSeconds) * time.Second)
	} else {
		s.insp = newGoIOS(&DeviceControl{})
	}
	s.busy.Store("")
	return s
}

func (s *Server) mcp(version string) *mcp.Server {
	srv := mcp.NewServer(&mcp.Implementation{Name: "xtools-mcp", Version: version}, &mcp.ServerOptions{
		Instructions: "Builds and runs the configured xtool (SwiftPM) iOS projects on the iPhone attached to the host. " +
			"Tools take a project name from the status tool, never a path. One build at a time. " +
			"If launch fails on a recent iOS, ask the user to start the app on the phone and read the logs. " +
			"With device control on, screenshot shows the screen, tap, swipe and press_button act on it, set_pasteboard is the way to type, and launch and kill start and stop apps. Take a screenshot after each action to see its effect.",
	})
	s.leases.alive = connected(srv)
	no := false
	yes := true
	mcp.AddTool(srv, &mcp.Tool{Name: "status", Description: "The configured projects, the connected devices, and whether xtool is set up (SDK, sign-in) and idevicesyslog/ideviceinstaller are there.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &no}}, s.status)
	mcp.AddTool(srv, &mcp.Tool{Name: "build", Description: "Compile a project with `xtool dev build` (no signing, no device), then compile the asset catalogs (*.xcassets) xtool copied into the app into Assets.car. Returns the compiler errors, what the catalogs lost, and the end of the output; build_log has the rest.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true, OpenWorldHint: &no}}, s.build)
	mcp.AddTool(srv, &mcp.Tool{Name: "run", Description: "Build a project like build (`xtool dev build`, then its asset catalogs), sign and install it on the device with `xtool install`, then launch it. Signing uses the Apple ID xtool is signed in with on the host.",
		Annotations: &mcp.ToolAnnotations{OpenWorldHint: &yes}}, s.runApp)
	if s.phone == nil {
		mcp.AddTool(srv, &mcp.Tool{Name: "launch", Description: "Launch a project's installed app on the device.",
			Annotations: &mcp.ToolAnnotations{OpenWorldHint: &no}}, s.launch)
	} else {
		mcp.AddTool(srv, &mcp.Tool{Name: "launch", Description: "Launch (or restart) a project's installed app, or an allowed app by bundle_id, on the device. Returns its process ID.",
			Annotations: &mcp.ToolAnnotations{OpenWorldHint: &no}}, s.launchAny)
		mcp.AddTool(srv, &mcp.Tool{Name: "kill", Description: "Stop a project's app on the device.",
			Annotations: &mcp.ToolAnnotations{IdempotentHint: true, OpenWorldHint: &no}}, s.killApp)
		mcp.AddTool(srv, &mcp.Tool{Name: "screenshot", Description: "A PNG of what the device's screen shows now, and its size in pixels: tap and swipe take coordinates in these pixels.",
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &no}}, s.screenshot)
		mcp.AddTool(srv, &mcp.Tool{Name: "tap", Description: "Tap the screen at x, y (pixels of the screenshot, portrait); hold_ms makes it a long press.",
			Annotations: &mcp.ToolAnnotations{OpenWorldHint: &no}}, s.tap)
		mcp.AddTool(srv, &mcp.Tool{Name: "swipe", Description: "Swipe from one point to another (pixels of the screenshot, portrait), e.g. to scroll. Set edge for system gestures: bottom (go home), top (notifications), left (back).",
			Annotations: &mcp.ToolAnnotations{OpenWorldHint: &no}}, s.swipe)
		mcp.AddTool(srv, &mcp.Tool{Name: "press_button", Description: "Press a hardware button: " + strings.Join(buttonNames(), ", ") + ".",
			Annotations: &mcp.ToolAnnotations{OpenWorldHint: &no}}, s.pressButton)
		mcp.AddTool(srv, &mcp.Tool{Name: "set_pasteboard", Description: "Put text on the device's pasteboard, to paste into a field (long-press it, then tap Paste): the way to type.",
			Annotations: &mcp.ToolAnnotations{OpenWorldHint: &no}}, s.setPasteboard)
		s.addOCRTools(srv)
		mcp.AddTool(srv, &mcp.Tool{Name: "perf", Description: "Sample the CPU and memory of a project's running app for some seconds: averages, peaks, memory growth and a row per second.",
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &no}}, s.perf)
		mcp.AddTool(srv, &mcp.Tool{Name: "release_device", Description: "Free the devices this session holds. A session that acts on a device (run, launch, kill, tap, swipe, press_button, set_pasteboard, tap_text, uninstall) holds it against other sessions until it has been idle a while; release it when done.",
			Annotations: &mcp.ToolAnnotations{IdempotentHint: true, OpenWorldHint: &no}}, s.releaseDevice)
	}
	mcp.AddTool(srv, &mcp.Tool{Name: "logs", Description: "Read the device log of a project's app process for some seconds (idevicesyslog), optionally launching the app first to catch its start.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &no}}, s.logs)
	mcp.AddTool(srv, &mcp.Tool{Name: "build_log", Description: "Lines of the full output of a project's last build or run, optionally only those matching a text.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &no}}, s.buildLog)
	mcp.AddTool(srv, &mcp.Tool{Name: "uninstall", Description: "Remove a project's app from the device, with all its data (a pairing, keys). Needs confirm set to the project name.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &yes, OpenWorldHint: &no}}, s.uninstall)
	s.addInsightTools(srv)
	if s.cfg.AppStoreConnect != nil {
		s.addASCTools(srv)
	}
	return srv
}

// MARK: Inputs

type projectIn struct {
	Project string `json:"project" jsonschema:"the project name, as the status tool lists it"`
}

type buildIn struct {
	Project       string `json:"project" jsonschema:"the project name"`
	Configuration string `json:"configuration,omitempty" jsonschema:"debug (default) or release"`
}

type runIn struct {
	Project       string `json:"project" jsonschema:"the project name"`
	Configuration string `json:"configuration,omitempty" jsonschema:"debug (default) or release"`
	UDID          string `json:"udid,omitempty" jsonschema:"the device; default: the configured or the only connected one"`
	NoLaunch      bool   `json:"no_launch,omitempty" jsonschema:"install only, do not launch"`
}

type deviceIn struct {
	Project string `json:"project" jsonschema:"the project name"`
	UDID    string `json:"udid,omitempty" jsonschema:"the device; default: the configured or the only connected one"`
}

type launchIn struct {
	Project  string `json:"project,omitempty" jsonschema:"the project name; or give bundle_id"`
	BundleID string `json:"bundle_id,omitempty" jsonschema:"another app's bundle ID, one the config allows (status lists them)"`
	UDID     string `json:"udid,omitempty" jsonschema:"the device; default: the configured or the only connected one"`
}

type screenshotIn struct {
	UDID string `json:"udid,omitempty" jsonschema:"the device; default: the configured or the only connected one"`
}

type tapIn struct {
	X      int    `json:"x" jsonschema:"pixels from the left of the screenshot"`
	Y      int    `json:"y" jsonschema:"pixels from the top of the screenshot"`
	HoldMS int    `json:"hold_ms,omitempty" jsonschema:"how long to hold, 0 to 5000 ms (default: a tap)"`
	UDID   string `json:"udid,omitempty" jsonschema:"the device; default: the configured or the only connected one"`
}

type swipeIn struct {
	FromX      int    `json:"from_x"`
	FromY      int    `json:"from_y"`
	ToX        int    `json:"to_x"`
	ToY        int    `json:"to_y"`
	DurationMS int    `json:"duration_ms,omitempty" jsonschema:"50 to 5000 ms (default 300)"`
	Edge       string `json:"edge,omitempty" jsonschema:"top, bottom, left or right: the edge the swipe starts at, for system gestures"`
	UDID       string `json:"udid,omitempty" jsonschema:"the device; default: the configured or the only connected one"`
}

type pressIn struct {
	Button string `json:"button" jsonschema:"home, lock, volumeup, volumedown, action or cameracontrol"`
	UDID   string `json:"udid,omitempty" jsonschema:"the device; default: the configured or the only connected one"`
}

type pasteIn struct {
	Text string `json:"text" jsonschema:"the text, up to 4096 characters"`
	UDID string `json:"udid,omitempty" jsonschema:"the device; default: the configured or the only connected one"`
}

type logsIn struct {
	Project string `json:"project" jsonschema:"the project name"`
	UDID    string `json:"udid,omitempty" jsonschema:"the device; default: the configured or the only connected one"`
	Seconds int    `json:"seconds,omitempty" jsonschema:"how long to read, 1 to 120 (default 15)"`
	Match   string `json:"match,omitempty" jsonschema:"only lines containing this text"`
	Launch  bool   `json:"launch,omitempty" jsonschema:"launch the app after the log is open, to catch its start"`
	All     bool   `json:"all_processes,omitempty" jsonschema:"every process, not only the app's (use with match)"`
}

type buildLogIn struct {
	Project string `json:"project" jsonschema:"the project name"`
	Match   string `json:"match,omitempty" jsonschema:"only lines containing this text"`
	From    int    `json:"from,omitempty" jsonschema:"first line, 1-based (default: the last 200 lines)"`
	Lines   int    `json:"lines,omitempty" jsonschema:"how many lines, up to 500 (default 200)"`
}

type uninstallIn struct {
	Project string `json:"project" jsonschema:"the project name"`
	UDID    string `json:"udid,omitempty" jsonschema:"the device; default: the configured or the only connected one"`
	Confirm string `json:"confirm" jsonschema:"the project name again, to confirm"`
}

// MARK: Tools

func (s *Server) status(ctx context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
	var b strings.Builder
	b.WriteString("Projects:\n")
	for _, n := range s.cfg.names() {
		p := s.cfg.Projects[n]
		fmt.Fprintf(&b, "- %s: %s (bundle ID %s, process %s)\n", n, p.Path, p.BundleID, orDash(p.Process))
	}
	if j := s.busy.Load().(string); j != "" {
		fmt.Fprintf(&b, "\nBusy: %s\n", j)
	}
	if _, err := exec.LookPath(s.cfg.Xtool); err != nil {
		fmt.Fprintf(&b, "\nxtool: not found (%s)\n", s.cfg.Xtool)
		return text(b.String()), nil, nil
	}
	sdk := run(ctx, "", 30*time.Second, nil, s.cfg.Xtool, "sdk", "status")
	fmt.Fprintf(&b, "\nxtool sdk status:\n%s\n", strings.TrimSpace(sdk.Output))
	// Only whether it is signed in: the status names the Apple ID.
	auth := run(ctx, "", 30*time.Second, nil, s.cfg.Xtool, "auth", "status")
	signedIn := auth.Exit == 0 && strings.HasPrefix(strings.TrimSpace(auth.Output), "Logged in")
	fmt.Fprintf(&b, "Signed in to Apple Developer Services: %v\n", signedIn)
	for _, t := range []string{s.cfg.Syslog, s.cfg.Installer} {
		_, err := exec.LookPath(t)
		fmt.Fprintf(&b, "%s: %v\n", filepath.Base(t), err == nil)
	}
	if dc := s.cfg.DeviceControl; dc != nil {
		fmt.Fprintf(&b, "Device control: on; other apps launch may start: %s\n", orDash(strings.Join(dc.BundleIDs, ", ")))
		if d, ok := s.phone.(interface{ ddiStatus() string }); ok {
			fmt.Fprintf(&b, "Developer disk image: %s\n", d.ddiStatus())
		}
		_, terr := exec.LookPath(s.cfg.Tesseract)
		fmt.Fprintf(&b, "tesseract (find, tap_text): %v\n", terr == nil)
		for udid, h := range s.leases.status() {
			fmt.Fprintf(&b, "Device %s held by a session (%s) since its %s at %s\n", udid, orDash(h.client), h.what, h.last.Format("15:04:05"))
		}
	} else {
		b.WriteString("Device control: off\n")
	}
	devs, err := s.devices(ctx)
	if err != nil {
		fmt.Fprintf(&b, "\nDevices: %v\n", err)
	} else if len(devs) == 0 {
		b.WriteString("\nDevices: none connected\n")
	} else {
		b.WriteString("\nDevices:\n")
		for _, d := range devs {
			fmt.Fprintf(&b, "- %s [%s]: %s\n", d.Name, d.Conn, d.UDID)
		}
	}
	return text(b.String()), nil, nil
}

func (s *Server) build(ctx context.Context, req *mcp.CallToolRequest, in buildIn) (*mcp.CallToolResult, any, error) {
	p, err := s.cfg.project(in.Project)
	if err != nil {
		return nil, nil, err
	}
	conf, err := configuration(in.Configuration)
	if err != nil {
		return nil, nil, err
	}
	unlock, err := s.lock("build " + in.Project)
	if err != nil {
		return nil, nil, err
	}
	defer unlock()
	r := s.xtool(ctx, req, in.Project, p.Path, buildTimeout, "dev", "build", "--configuration", conf)
	r, _, _ = s.catalogs(in.Project, p.Path, r)
	return s.report(in.Project, "build", r), nil, nil
}

func (s *Server) runApp(ctx context.Context, req *mcp.CallToolRequest, in runIn) (*mcp.CallToolResult, any, error) {
	p, err := s.cfg.project(in.Project)
	if err != nil {
		return nil, nil, err
	}
	conf, err := configuration(in.Configuration)
	if err != nil {
		return nil, nil, err
	}
	udid, err := s.actOn(ctx, req, in.UDID)
	if err != nil {
		return nil, nil, err
	}
	unlock, err := s.lock("run " + in.Project)
	if err != nil {
		return nil, nil, err
	}
	defer unlock()
	// `xtool dev run` builds, signs and installs in one go, with no step in
	// between to compile asset catalogs. It is `xtool dev build` and then
	// the installer `xtool install` runs too (same IntegratedInstaller, same
	// options), so run does those two with the catalogs between them.
	r := s.xtool(ctx, req, in.Project, p.Path, buildTimeout, "dev", "build", "--configuration", conf)
	r, app, ok := s.catalogs(in.Project, p.Path, r)
	if ok {
		r = s.install(ctx, in.Project, p, udid, app, r)
	} else if r.Err == nil && r.Exit == 0 {
		r.Exit = 1 // built, but there is no app to install
	}
	res := s.report(in.Project, "run", r)
	if r.Exit != 0 || r.Err != nil || in.NoLaunch {
		return res, nil, nil
	}
	msg, lerr := s.launchApp(ctx, p, udid)
	if lerr != nil {
		res.Content = append(res.Content, &mcp.TextContent{Text: "Installed, but not launched: " + lerr.Error()})
	} else {
		res.Content = append(res.Content, &mcp.TextContent{Text: msg})
	}
	return res, nil, nil
}

func (s *Server) launch(ctx context.Context, req *mcp.CallToolRequest, in deviceIn) (*mcp.CallToolResult, any, error) {
	p, err := s.cfg.project(in.Project)
	if err != nil {
		return nil, nil, err
	}
	udid, err := s.actOn(ctx, req, in.UDID)
	if err != nil {
		return nil, nil, err
	}
	msg, err := s.launchApp(ctx, p, udid)
	if err != nil {
		return nil, nil, err
	}
	return text(msg), nil, nil
}

func (s *Server) launchAny(ctx context.Context, req *mcp.CallToolRequest, in launchIn) (*mcp.CallToolResult, any, error) {
	if (in.Project == "") == (in.BundleID == "") {
		return nil, nil, fmt.Errorf("give project or bundle_id")
	}
	if in.BundleID != "" && !slices.Contains(s.cfg.DeviceControl.BundleIDs, in.BundleID) {
		return nil, nil, fmt.Errorf("bundle_id %q is not allowed; allowed: %s (device_control.bundle_ids in the config)", in.BundleID, orDash(strings.Join(s.cfg.DeviceControl.BundleIDs, ", ")))
	}
	udid, err := s.actOn(ctx, req, in.UDID)
	if err != nil {
		return nil, nil, err
	}
	var msg string
	if in.BundleID != "" {
		msg, err = s.startApp(ctx, udid, in.BundleID)
	} else {
		p, perr := s.cfg.project(in.Project)
		if perr != nil {
			return nil, nil, perr
		}
		msg, err = s.launchApp(ctx, p, udid)
	}
	if err != nil {
		return nil, nil, err
	}
	return text(msg), nil, nil
}

func (s *Server) killApp(ctx context.Context, req *mcp.CallToolRequest, in deviceIn) (*mcp.CallToolResult, any, error) {
	p, err := s.cfg.project(in.Project)
	if err != nil {
		return nil, nil, err
	}
	if p.Process == "" {
		return nil, nil, fmt.Errorf("project %q has no process name; set process in the config", in.Project)
	}
	udid, err := s.actOn(ctx, req, in.UDID)
	if err != nil {
		return nil, nil, err
	}
	n, err := s.stopApp(ctx, udid, p.Process)
	if err != nil {
		return nil, nil, err
	}
	if n == 0 {
		return text(p.Process + " is not running."), nil, nil
	}
	return text(fmt.Sprintf("Stopped %s (%d process(es)).", p.Process, n)), nil, nil
}

// stopApp kills the processes of the app named name and says how many.
func (s *Server) stopApp(ctx context.Context, udid, name string) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, deviceTimeout)
	defer cancel()
	ps, err := s.phone.processes(ctx, udid)
	if err != nil {
		return 0, err
	}
	mine := appProcesses(ps, name)
	for _, x := range mine {
		if err := s.phone.kill(ctx, udid, x.PID); err != nil {
			return 0, fmt.Errorf("kill %s (process %d): %w", name, x.PID, err)
		}
	}
	return len(mine), nil
}

func (s *Server) screenshot(ctx context.Context, req *mcp.CallToolRequest, in screenshotIn) (*mcp.CallToolResult, any, error) {
	udid, err := s.device(ctx, in.UDID)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, deviceTimeout)
	defer cancel()
	png, size, err := s.capture(ctx, udid)
	if err != nil {
		return nil, nil, err
	}
	return &mcp.CallToolResult{Content: []mcp.Content{
		&mcp.ImageContent{Data: png, MIMEType: "image/png"},
		&mcp.TextContent{Text: fmt.Sprintf("%d×%d pixels; tap and swipe take coordinates in these.", size.X, size.Y)},
	}}, nil, nil
}

// capture takes a screenshot and keeps the screen's size for tap and swipe.
func (s *Server) capture(ctx context.Context, udid string) ([]byte, image.Point, error) {
	data, err := s.phone.screenshot(ctx, udid)
	if err != nil {
		return nil, image.Point{}, err
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, image.Point{}, fmt.Errorf("screenshot is no PNG: %w", err)
	}
	size := image.Pt(cfg.Width, cfg.Height)
	s.screens.Store(udid, size)
	return data, size, nil
}

// point turns screenshot pixels into the 0 to 1 the device takes. Without
// an earlier screenshot it takes one to learn the screen's size.
func (s *Server) point(ctx context.Context, udid string, x, y int) (hid.NormalizedPoint, error) {
	v, ok := s.screens.Load(udid)
	if !ok {
		if _, _, err := s.capture(ctx, udid); err != nil {
			return hid.NormalizedPoint{}, err
		}
		v, _ = s.screens.Load(udid)
	}
	size := v.(image.Point)
	if x < 0 || y < 0 || x >= size.X || y >= size.Y {
		return hid.NormalizedPoint{}, fmt.Errorf("%d, %d is off the screen (%d×%d pixels)", x, y, size.X, size.Y)
	}
	return hid.NormalizedPoint{X: (float64(x) + 0.5) / float64(size.X), Y: (float64(y) + 0.5) / float64(size.Y)}, nil
}

func (s *Server) tap(ctx context.Context, req *mcp.CallToolRequest, in tapIn) (*mcp.CallToolResult, any, error) {
	if in.HoldMS < 0 || in.HoldMS > 5000 {
		return nil, nil, fmt.Errorf("hold_ms must be 0 to 5000")
	}
	udid, err := s.actOn(ctx, req, in.UDID)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, deviceTimeout)
	defer cancel()
	p, err := s.point(ctx, udid, in.X, in.Y)
	if err != nil {
		return nil, nil, err
	}
	hold := time.Duration(max(in.HoldMS, 60)) * time.Millisecond
	if err := s.phone.touch(ctx, udid, []hid.NormalizedPoint{p}, hold, hid.EdgeNone); err != nil {
		return nil, nil, err
	}
	time.Sleep(s.settle)
	return text(fmt.Sprintf("Tapped %d, %d.", in.X, in.Y)), nil, nil
}

var edges = map[string]hid.Edge{"": hid.EdgeNone, "top": hid.EdgeTop, "bottom": hid.EdgeBottom, "left": hid.EdgeLeft, "right": hid.EdgeRight}

func (s *Server) swipe(ctx context.Context, req *mcp.CallToolRequest, in swipeIn) (*mcp.CallToolResult, any, error) {
	if in.DurationMS == 0 {
		in.DurationMS = 300
	}
	if in.DurationMS < 50 || in.DurationMS > 5000 {
		return nil, nil, fmt.Errorf("duration_ms must be 50 to 5000")
	}
	edge, ok := edges[strings.ToLower(in.Edge)]
	if !ok {
		return nil, nil, fmt.Errorf("edge must be top, bottom, left or right")
	}
	udid, err := s.actOn(ctx, req, in.UDID)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, deviceTimeout)
	defer cancel()
	from, err := s.point(ctx, udid, in.FromX, in.FromY)
	if err != nil {
		return nil, nil, err
	}
	to, err := s.point(ctx, udid, in.ToX, in.ToY)
	if err != nil {
		return nil, nil, err
	}
	if err := s.phone.touch(ctx, udid, swipePath(from, to, 12), time.Duration(in.DurationMS)*time.Millisecond, edge); err != nil {
		return nil, nil, err
	}
	time.Sleep(s.settle)
	return text(fmt.Sprintf("Swiped from %d, %d to %d, %d.", in.FromX, in.FromY, in.ToX, in.ToY)), nil, nil
}

// swipePath is from, steps points in between, and to.
func swipePath(from, to hid.NormalizedPoint, steps int) []hid.NormalizedPoint {
	path := make([]hid.NormalizedPoint, 0, steps+2)
	for i := 0; i <= steps+1; i++ {
		f := float64(i) / float64(steps+1)
		path = append(path, hid.NormalizedPoint{X: from.X + (to.X-from.X)*f, Y: from.Y + (to.Y-from.Y)*f})
	}
	return path
}

func buttonNames() []string {
	var n []string
	for _, b := range hid.Buttons() {
		n = append(n, b.String())
	}
	return n
}

func (s *Server) pressButton(ctx context.Context, req *mcp.CallToolRequest, in pressIn) (*mcp.CallToolResult, any, error) {
	b, err := hid.ParseButton(in.Button)
	if err != nil {
		return nil, nil, err
	}
	udid, err := s.actOn(ctx, req, in.UDID)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, deviceTimeout)
	defer cancel()
	if err := s.phone.press(ctx, udid, b); err != nil {
		return nil, nil, err
	}
	time.Sleep(s.settle)
	return text("Pressed " + b.String() + "."), nil, nil
}

func (s *Server) setPasteboard(ctx context.Context, req *mcp.CallToolRequest, in pasteIn) (*mcp.CallToolResult, any, error) {
	if in.Text == "" || utf8.RuneCountInString(in.Text) > 4096 {
		return nil, nil, fmt.Errorf("text must be 1 to 4096 characters")
	}
	udid, err := s.actOn(ctx, req, in.UDID)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, deviceTimeout)
	defer cancel()
	if err := s.phone.setPasteboard(ctx, udid, in.Text); err != nil {
		return nil, nil, err
	}
	return text(fmt.Sprintf("Put %d characters on the pasteboard.", utf8.RuneCountInString(in.Text))), nil, nil
}

func (s *Server) logs(ctx context.Context, req *mcp.CallToolRequest, in logsIn) (*mcp.CallToolResult, any, error) {
	p, err := s.cfg.project(in.Project)
	if err != nil {
		return nil, nil, err
	}
	if in.Seconds == 0 {
		in.Seconds = 15
	}
	if in.Seconds < 1 || in.Seconds > maxLogSeconds {
		return nil, nil, fmt.Errorf("seconds must be 1 to %d", maxLogSeconds)
	}
	if !in.All && p.Process == "" {
		return nil, nil, fmt.Errorf("project %q has no process name; set process in the config, or use all_processes with match", in.Project)
	}
	if in.All && in.Match == "" {
		return nil, nil, fmt.Errorf("all_processes needs match: the whole device log is too much")
	}
	if _, err := exec.LookPath(s.cfg.Syslog); err != nil {
		return nil, nil, fmt.Errorf("idevicesyslog not found (%s): install libimobiledevice-utils on the host", s.cfg.Syslog)
	}
	udid, err := s.device(ctx, in.UDID)
	if err != nil {
		return nil, nil, err
	}
	args := []string{"-u", udid, "--no-colors"}
	if !in.All {
		args = append(args, "-p", p.Process)
	}
	if in.Match != "" {
		args = append(args, "-m", in.Match)
	}
	var (
		mu    sync.Mutex
		lines []string
		size  int
		cut   bool
	)
	collect := func(l string) {
		mu.Lock()
		defer mu.Unlock()
		if strings.HasPrefix(l, "[connected") || strings.HasPrefix(l, "[disconnected") {
			return
		}
		if size+len(l) > maxLogBytes {
			cut = true
			return
		}
		size += len(l) + 1
		lines = append(lines, l)
	}
	var launchNote string
	done := make(chan struct{})
	if in.Launch {
		go func() {
			defer close(done)
			time.Sleep(1500 * time.Millisecond) // the log first
			if msg, err := s.launchApp(ctx, p, udid); err != nil {
				launchNote = "Launch failed: " + err.Error()
			} else {
				launchNote = msg
			}
		}()
	} else {
		close(done)
	}
	r := run(ctx, "", time.Duration(in.Seconds)*time.Second, collect, s.cfg.Syslog, args...)
	<-done
	if r.Err != nil && r.Err.Error() != fmt.Sprintf("timed out after %s", time.Duration(in.Seconds)*time.Second) {
		return nil, nil, fmt.Errorf("idevicesyslog: %v", r.Err)
	}
	if r.Err == nil && r.Exit != 0 {
		return nil, nil, fmt.Errorf("idevicesyslog ended with %d:\n%s", r.Exit, tail(r.Output, 20))
	}
	mu.Lock()
	defer mu.Unlock()
	var b strings.Builder
	if launchNote != "" {
		b.WriteString(launchNote + "\n")
	}
	fmt.Fprintf(&b, "%d log lines in %ds", len(lines), in.Seconds)
	if cut {
		fmt.Fprintf(&b, " (cut at %d KiB; narrow it with match)", maxLogBytes>>10)
	}
	b.WriteString(":\n" + strings.Join(lines, "\n"))
	return text(b.String()), nil, nil
}

func (s *Server) buildLog(ctx context.Context, req *mcp.CallToolRequest, in buildLogIn) (*mcp.CallToolResult, any, error) {
	if _, err := s.cfg.project(in.Project); err != nil {
		return nil, nil, err
	}
	data, err := os.ReadFile(s.logPath(in.Project))
	if os.IsNotExist(err) {
		return nil, nil, fmt.Errorf("no build of %q yet", in.Project)
	} else if err != nil {
		return nil, nil, err
	}
	all := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	type numbered struct {
		n int
		s string
	}
	var sel []numbered
	for i, l := range all {
		if in.Match == "" || strings.Contains(l, in.Match) {
			sel = append(sel, numbered{i + 1, l})
		}
	}
	n := in.Lines
	if n <= 0 || n > 500 {
		n = 200
	}
	start := len(sel) - n
	if in.From > 0 {
		start = 0
		for start < len(sel) && sel[start].n < in.From {
			start++
		}
	}
	start = max(start, 0)
	end := min(start+n, len(sel))
	var b strings.Builder
	fmt.Fprintf(&b, "%d lines in the log, %d selected, showing %d:\n", len(all), len(sel), end-start)
	for _, x := range sel[start:end] {
		fmt.Fprintf(&b, "%5d  %s\n", x.n, x.s)
	}
	return text(b.String()), nil, nil
}

func (s *Server) uninstall(ctx context.Context, req *mcp.CallToolRequest, in uninstallIn) (*mcp.CallToolResult, any, error) {
	p, err := s.cfg.project(in.Project)
	if err != nil {
		return nil, nil, err
	}
	if in.Confirm != in.Project {
		return nil, nil, fmt.Errorf("set confirm to %q to remove the app and its data", in.Project)
	}
	udid, err := s.actOn(ctx, req, in.UDID)
	if err != nil {
		return nil, nil, err
	}
	id, err := s.installedID(ctx, p, udid)
	if err != nil {
		return nil, nil, err
	}
	r := run(ctx, "", deviceTimeout, nil, s.cfg.Xtool, "uninstall", "--udid", udid, id)
	if r.Err != nil || r.Exit != 0 {
		return nil, nil, fmt.Errorf("uninstall %s failed (%s):\n%s", id, exitText(r), tail(r.Output, 20))
	}
	return text("Removed " + id + " from " + udid), nil, nil
}

// MARK: Helpers

func (s *Server) lock(what string) (func(), error) {
	if !s.job.TryLock() {
		return nil, fmt.Errorf("busy: %s; try again when it is done", s.busy.Load().(string))
	}
	s.busy.Store(fmt.Sprintf("%s (since %s)", what, time.Now().Format("15:04:05")))
	return func() { s.busy.Store(""); s.job.Unlock() }, nil
}

// xtool runs an xtool command in a project, keeps its whole output in the
// state dir, and reports progress (the latest line) to a client that asked
// for it.
func (s *Server) xtool(ctx context.Context, req *mcp.CallToolRequest, project, dir string, timeout time.Duration, args ...string) result {
	var last atomic.Value
	last.Store("")
	var count atomic.Int64
	stop := make(chan struct{})
	defer close(stop)
	if token := req.Params.GetProgressToken(); token != nil && req.Session != nil {
		go func() {
			t := time.NewTicker(10 * time.Second)
			defer t.Stop()
			for {
				select {
				case <-stop:
					return
				case <-t.C:
					_ = req.Session.NotifyProgress(ctx, &mcp.ProgressNotificationParams{
						ProgressToken: token, Progress: float64(count.Load()), Message: last.Load().(string),
					})
				}
			}
		}()
	}
	onLine := func(l string) { last.Store(l); count.Add(1) }
	var r result
	pre, err := s.preBuild(ctx, project, dir, timeout, onLine, args)
	switch {
	case err != nil:
		r = result{Exit: -1, Err: err, Output: pre}
	default:
		r = run(ctx, dir, timeout, onLine, s.cfg.Xtool, args...)
		r.Output = pre + r.Output
	}
	s.saveLog(project, r.Output)
	return r
}

// catalogs compiles the asset catalogs in the app a successful build left
// (compileCatalogs) and adds what it did to the build's output and log. It
// returns the app and whether the build is still good.
func (s *Server) catalogs(project, dir string, r result) (result, string, bool) {
	if r.Err != nil || r.Exit != 0 {
		return r, "", false
	}
	app, err := builtApp(dir)
	if err != nil {
		r.Output += "\nwarning: asset catalogs not checked: " + err.Error() + "\n"
		s.saveLog(project, r.Output)
		return r, "", false
	}
	out, err := compileCatalogs(app, nil)
	if out != "" {
		r.Output += "\nAsset catalogs:\n" + out
	}
	if err != nil {
		r.Output += "error: asset catalogs: " + err.Error() + "\n"
		r.Exit = 1
	}
	s.saveLog(project, r.Output)
	return r, app, err == nil
}

// install installs a built app with `xtool install` and adds its output to
// the build's. iOS stages an update of a running app and finishes it only
// when the app quits, so `xtool install` (and `xtool dev run`) waits at
// "[Installing] 100%" until then: with device control the app is stopped
// first.
func (s *Server) install(ctx context.Context, project string, p *Project, udid, app string, r result) result {
	if s.phone != nil && p.Process != "" {
		switch n, err := s.stopApp(ctx, udid, p.Process); {
		case err != nil:
			r.Output += "\nCould not stop " + p.Process + " before installing (" + err.Error() + "): the install finishes only when it quits.\n"
		case n > 0:
			r.Output += "\nStopped " + p.Process + " before installing: iOS finishes an update only when the app is not running.\n"
		}
	}
	ir := run(ctx, p.Path, installTimeout, nil, s.cfg.Xtool, "install", "--udid", udid, app)
	r.Output += "\n$ xtool install --udid " + udid + " " + app + "\n" + ir.Output
	r.Exit, r.Err, r.Duration = ir.Exit, ir.Err, r.Duration+ir.Duration
	if ir.Err != nil && strings.Contains(ir.Output, "[Installing] 100%") {
		r.Output += "\nThe install waited at \"Installing 100%\": iOS finishes it only when the app quits. Close " + p.Process + " on the phone (or turn on device control, so run stops it) and run again.\n"
	}
	s.saveLog(project, r.Output)
	return r
}

func (s *Server) saveLog(project, output string) {
	if err := os.MkdirAll(s.cfg.StateDir, 0o700); err == nil {
		_ = os.WriteFile(s.logPath(project), []byte(output), 0o600)
	}
}

func (s *Server) logPath(project string) string {
	return filepath.Join(s.cfg.StateDir, project+".log")
}

// report turns a build or run into what the model needs: the outcome, the
// compiler errors, and the end of the output.
func (s *Server) report(project, what string, r result) *mcp.CallToolResult {
	var b strings.Builder
	ok := r.Err == nil && r.Exit == 0
	if ok {
		fmt.Fprintf(&b, "%s of %s succeeded in %s.\n", what, project, r.Duration)
	} else {
		fmt.Fprintf(&b, "%s of %s FAILED (%s) after %s.\n", what, project, exitText(r), r.Duration)
	}
	errs, warnings := diagnostics(r.Output, maxErrors)
	if len(errs) > 0 {
		fmt.Fprintf(&b, "\n%d error(s)", len(errs))
		if len(errs) == maxErrors {
			b.WriteString(" (first ones; build_log with match \"error:\" has all)")
		}
		b.WriteString(":\n" + strings.Join(errs, "\n\n") + "\n")
	}
	if warnings > 0 {
		fmt.Fprintf(&b, "\n%d warning(s): build_log with match \"warning:\" lists them.\n", warnings)
	}
	if hint := hintFor(r.Output); hint != "" {
		b.WriteString("\nHint: " + hint + "\n")
	}
	fmt.Fprintf(&b, "\nEnd of the output:\n%s\n", tail(r.Output, tailLines))
	res := text(b.String())
	res.IsError = !ok
	return res
}

func hintFor(out string) string {
	switch {
	case strings.Contains(out, "requires logging in with `xtool auth`"), strings.Contains(out, "xtool auth"):
		return "sign in on the host: xtool auth login"
	case strings.Contains(out, "must be revoked"):
		return "xtool wants to revoke a certificate and asks on the terminal: run `xtool dev run` once on the host and answer it"
	case strings.Contains(strings.ToLower(out), "no darwin sdk"), strings.Contains(out, "xtool sdk install"), strings.Contains(out, "xtool setup"):
		return "the iOS SDK is missing on the host: xtool setup, or xtool sdk install <Xcode.xip>"
	case strings.Contains(out, "Choose device"):
		return "several devices: pass udid, or set udid in the config"
	}
	return ""
}

type device struct{ Name, Conn, UDID string }

var deviceLine = regexp.MustCompile(`^(.*) \[(usb|network)\]: ([0-9A-Fa-f-]{20,})$`)

func (s *Server) devices(ctx context.Context) ([]device, error) {
	r := run(ctx, "", 30*time.Second, nil, s.cfg.Xtool, "devices", "--no-wait")
	if r.Err != nil || r.Exit != 0 {
		return nil, fmt.Errorf("xtool devices failed (%s): %s", exitText(r), tail(r.Output, 5))
	}
	var out []device
	for _, l := range strings.Split(r.Output, "\n") {
		if m := deviceLine.FindStringSubmatch(strings.TrimSpace(l)); m != nil {
			out = append(out, device{m[1], m[2], m[3]})
		}
	}
	return out, nil
}

// device picks the device: the one asked for, the configured one, or the
// only one connected.
func (s *Server) device(ctx context.Context, udid string) (string, error) {
	if udid != "" {
		if !regexp.MustCompile(`^[0-9A-Fa-f-]{20,}$`).MatchString(udid) {
			return "", fmt.Errorf("udid %q does not look like a device ID", udid)
		}
		return udid, nil
	}
	if s.cfg.UDID != "" {
		return s.cfg.UDID, nil
	}
	devs, err := s.devices(ctx)
	if err != nil {
		return "", err
	}
	switch len(devs) {
	case 0:
		return "", fmt.Errorf("no device connected: attach the iPhone by USB, unlock it and trust this computer")
	case 1:
		return devs[0].UDID, nil
	}
	var names []string
	for _, d := range devs {
		names = append(names, fmt.Sprintf("%s [%s] %s", d.Name, d.Conn, d.UDID))
	}
	return "", fmt.Errorf("several devices, pass udid: %s", strings.Join(names, "; "))
}

func (s *Server) launchApp(ctx context.Context, p *Project, udid string) (string, error) {
	id, err := s.installedID(ctx, p, udid)
	if err != nil {
		return "", err
	}
	if s.phone != nil {
		return s.startApp(ctx, udid, id)
	}
	r := run(ctx, "", deviceTimeout, nil, s.cfg.Xtool, "launch", "--udid", udid, id)
	if r.Err != nil || r.Exit != 0 {
		out := tail(r.Output, 10)
		if strings.Contains(out, "Launch failed") || strings.Contains(out, "debugserver") || strings.Contains(strings.ToLower(out), "developer disk image") {
			out += "\n(launching needs Developer Mode on the phone and the developer disk image, which xtool does not mount; on a recent iOS, start the app on the phone and use logs)"
		}
		return "", fmt.Errorf("launch %s failed (%s):\n%s", id, exitText(r), out)
	}
	return "Launched " + id + ".", nil
}

func (s *Server) startApp(ctx context.Context, udid, id string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, deviceTimeout)
	defer cancel()
	pid, err := s.phone.launch(ctx, udid, id)
	if err != nil {
		return "", fmt.Errorf("launch %s: %w", id, err)
	}
	return fmt.Sprintf("Launched %s (process %d).", id, pid), nil
}

// installedID is the bundle ID on the device. xtool signs an app as
// "XTL-<id>.<bundle ID>"; the configured one wins, else ideviceinstaller
// finds it, else the plain bundle ID.
func (s *Server) installedID(ctx context.Context, p *Project, udid string) (string, error) {
	if p.InstalledBundleID != "" {
		return p.InstalledBundleID, nil
	}
	if _, err := exec.LookPath(s.cfg.Installer); err != nil {
		return p.BundleID, nil
	}
	// "list" is the current form, "-l" the older one (1.1, as in Debian
	// and Ubuntu); an old version may answer "list" with its usage.
	for _, args := range [][]string{{"-u", udid, "list"}, {"-u", udid, "-l"}} {
		r := run(ctx, "", deviceTimeout, nil, s.cfg.Installer, args...)
		if r.Err != nil || r.Exit != 0 {
			continue
		}
		if id := findInstalled(r.Output, p.BundleID); id != "" {
			return id, nil
		}
	}
	return p.BundleID, nil
}

// findInstalled picks the bundle ID from ideviceinstaller's list: the
// exact one, else one xtool prefixed ("XTL-ABCD1234.com.example.app").
// Lines start with the ID: "id, "1", "Name"" (1.2 and newer) or
// "id - Name 1" (1.1).
func findInstalled(list, bundleID string) string {
	var prefixed string
	for _, l := range strings.Split(list, "\n") {
		f := strings.FieldsFunc(l, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' })
		if len(f) == 0 {
			continue
		}
		id := f[0]
		if id == bundleID {
			return id
		}
		if strings.HasPrefix(id, "XTL-") && strings.HasSuffix(id, "."+bundleID) && strings.Count(id, ".") == strings.Count(bundleID, ".")+1 {
			prefixed = id
		}
	}
	return prefixed
}

func configuration(c string) (string, error) {
	switch strings.ToLower(c) {
	case "", "debug":
		return "debug", nil
	case "release":
		return "release", nil
	}
	return "", fmt.Errorf("configuration must be debug or release")
}

func exitText(r result) string {
	if r.Err != nil {
		return r.Err.Error()
	}
	return fmt.Sprintf("exit %d", r.Exit)
}

func text(s string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: s}}}
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
