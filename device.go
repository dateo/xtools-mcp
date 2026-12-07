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
	"context"
	"fmt"
	"log/slog"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/danielpaulus/go-ios/ios"
	"github.com/danielpaulus/go-ios/ios/appservice"
	"github.com/danielpaulus/go-ios/ios/golog"
	"github.com/danielpaulus/go-ios/ios/imagemounter"
	"github.com/danielpaulus/go-ios/ios/instruments"
	"github.com/danielpaulus/go-ios/ios/screencapture"
	"github.com/danielpaulus/go-ios/ios/tunnel"
)

// phone is what the device tools need from the iPhone. goIOS is the real
// one; the tests use a fake.
type phone interface {
	screenshot(ctx context.Context, udid string) ([]byte, error)
	launch(ctx context.Context, udid, bundleID string) (pid int, err error)
	processes(ctx context.Context, udid string) ([]process, error)
	kill(ctx context.Context, udid string, pid int) error
}

type process struct {
	PID int
	// Path is the executable, e.g.
	// file:///private/var/containers/Bundle/Application/<UUID>/Testudo.app/Testudo
	Path string
}

// appProcesses are the processes of an app whose executable is name.
func appProcesses(ps []process, name string) []process {
	var out []process
	for _, p := range ps {
		if path.Base(p.Path) == name && strings.HasSuffix(path.Dir(p.Path), ".app") {
			out = append(out, p)
		}
	}
	return out
}

// goIOS reaches the phone through go-ios. iOS 17.4 and newer only talk to
// developer services over a CoreDevice tunnel: it runs in this process, in
// user space (no TUN device, no root), and starts with the first call.
type goIOS struct {
	dir    string // go-ios' own identity
	ddiDir string // developer disk images
	port   int    // first local port of the tunnels

	once     sync.Once
	startErr error
	tm       *tunnel.TunnelManager

	mu      sync.Mutex
	entries map[string]ios.DeviceEntry // per device, for its current tunnel
	mounted map[string]bool            // per tunnel address
}

const tunnelWait = 30 * time.Second

func newGoIOS(dc *DeviceControl) *goIOS {
	return &goIOS{dir: dc.StateDir, ddiDir: dc.DDIDir, port: dc.TunnelPort,
		entries: map[string]ios.DeviceEntry{}, mounted: map[string]bool{}}
}

func (g *goIOS) start() error {
	g.once.Do(func() {
		// go-ios logs a lot at Info; stdout is the MCP channel in stdio mode.
		golog.SetLogger(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn})))
		if err := os.MkdirAll(g.dir, 0o700); err != nil {
			g.startErr = err
			return
		}
		pm, err := tunnel.NewPairRecordManager(g.dir)
		if err != nil {
			g.startErr = err
			return
		}
		g.tm = tunnel.NewTunnelManagerForDevice(pm, true, "", g.port)
		go func() {
			for {
				// An error is a device being plugged in or out; the next round retries.
				_ = g.tm.UpdateTunnels(context.Background())
				time.Sleep(time.Second)
			}
		}()
	})
	return g.startErr
}

// device returns the device with its tunnel, its services listed and the
// developer disk image mounted.
func (g *goIOS) device(ctx context.Context, udid string) (ios.DeviceEntry, error) {
	if err := g.start(); err != nil {
		return ios.DeviceEntry{}, fmt.Errorf("device control: %w", err)
	}
	var t tunnel.Tunnel
	deadline := time.Now().Add(tunnelWait)
	for {
		t, _ = g.tm.FindTunnel(udid)
		if t.Udid != "" {
			break
		}
		if time.Now().After(deadline) {
			return ios.DeviceEntry{}, fmt.Errorf("no tunnel to %s after %s: the phone needs iOS 17.4 or newer, Developer Mode on, and to be unlocked and trusting this computer", udid, tunnelWait)
		}
		select {
		case <-ctx.Done():
			return ios.DeviceEntry{}, ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if d, ok := g.entries[udid]; ok && d.Address == t.Address && d.UserspaceTUNPort == t.UserspaceTUNPort {
		return d, nil
	}
	d, err := ios.GetDevice(udid)
	if err != nil {
		return ios.DeviceEntry{}, err
	}
	d.UserspaceTUN = true
	d.UserspaceTUNHost = "localhost"
	d.UserspaceTUNPort = t.UserspaceTUNPort
	rsd, err := ios.NewWithAddrPortDevice(t.Address, t.RsdPort, d)
	if err != nil {
		return ios.DeviceEntry{}, fmt.Errorf("service discovery on %s: %w", udid, err)
	}
	defer rsd.Close()
	// Not HandshakeAsHost: the tunnel manager announced the host already,
	// and a second announcement moves the device's services (iOS 27.2).
	services, err := rsd.Handshake()
	if err != nil {
		return ios.DeviceEntry{}, fmt.Errorf("service discovery on %s: %w", udid, err)
	}
	d.Address = t.Address
	d.Rsd = services
	if !g.mounted[t.Address] {
		if err := g.mountDDI(d); err != nil {
			return ios.DeviceEntry{}, err
		}
		g.mounted[t.Address] = true
	}
	g.entries[udid] = d
	return d, nil
}

// mountDDI mounts the developer disk image unless one is mounted already
// (Xcode's, or ours from before). It uses a personalized image in ddi_dir
// when there is one, else go-ios downloads one into it.
func (g *goIOS) mountDDI(d ios.DeviceEntry) error {
	m, err := imagemounter.NewImageMounter(d)
	if err != nil {
		return fmt.Errorf("developer disk image: %w", err)
	}
	images, err := m.ListImages()
	m.Close()
	if err != nil {
		return fmt.Errorf("developer disk image: %w", err)
	}
	if len(images) > 0 {
		return nil
	}
	p, err := imagemounter.DownloadImageFor(d, g.ddiDir)
	if err != nil {
		return fmt.Errorf("developer disk image: no image in %s and the download failed: %w", g.ddiDir, err)
	}
	if err := imagemounter.MountImage(d, p); err != nil {
		return fmt.Errorf("developer disk image %s: %w (is Developer Mode on?)", p, err)
	}
	return nil
}

func (g *goIOS) screenshot(ctx context.Context, udid string) ([]byte, error) {
	d, err := g.device(ctx, udid)
	if err != nil {
		return nil, err
	}
	// The CoreDevice service (newer images), else the instruments one.
	var first error
	if sc, err := screencapture.New(d); err == nil {
		png, err := sc.TakeScreenshot(ctx, screencapture.ScreenshotOptions{})
		sc.Close()
		if err == nil {
			return png, nil
		}
		first = err
	} else {
		first = err
	}
	ss, err := instruments.NewScreenshotService(d)
	if err != nil {
		return nil, fmt.Errorf("screenshot: %w; %w", first, err)
	}
	defer ss.Close()
	png, err := ss.TakeScreenshot()
	if err != nil {
		return nil, fmt.Errorf("screenshot: %w; %w", first, err)
	}
	return png, nil
}

func (g *goIOS) appService(ctx context.Context, udid string) (*appservice.Connection, error) {
	d, err := g.device(ctx, udid)
	if err != nil {
		return nil, err
	}
	return appservice.New(d)
}

func (g *goIOS) launch(ctx context.Context, udid, bundleID string) (int, error) {
	as, err := g.appService(ctx, udid)
	if err != nil {
		return 0, err
	}
	defer as.Close()
	return as.LaunchApp(bundleID, nil, nil, nil, true)
}

func (g *goIOS) processes(ctx context.Context, udid string) ([]process, error) {
	as, err := g.appService(ctx, udid)
	if err != nil {
		return nil, err
	}
	defer as.Close()
	ps, err := as.ListProcesses()
	if err != nil {
		return nil, err
	}
	out := make([]process, 0, len(ps))
	for _, p := range ps {
		out = append(out, process{PID: p.Pid, Path: p.Path})
	}
	return out, nil
}

func (g *goIOS) kill(ctx context.Context, udid string, pid int) error {
	as, err := g.appService(ctx, udid)
	if err != nil {
		return err
	}
	defer as.Close()
	return as.KillProcess(pid)
}
