/*
 * Copyright (c) 2026 Noah Zeumer
 *
 * Project: xtools-mcp
 * Created: 2026-12-07
 * Updated: 2026-12-08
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
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Config says which projects the server may build and with which tools.
// Tools only ever take a project's name, never a path or a command.
type Config struct {
	// Xtool is the xtool binary (default "xtool" on the PATH).
	Xtool string `json:"xtool,omitempty"`
	// Syslog is libimobiledevice's idevicesyslog, for the logs tool.
	Syslog string `json:"idevicesyslog,omitempty"`
	// Installer is libimobiledevice's ideviceinstaller, to find the bundle
	// ID xtool installed an app under (it prefixes "XTL-<id>.").
	Installer string `json:"ideviceinstaller,omitempty"`
	// Tesseract reads the text on the screen for find and tap_text
	// (default "tesseract" on the PATH).
	Tesseract string `json:"tesseract,omitempty"`
	// UDID is the device to use when a call names none. Empty: the only
	// connected device.
	UDID string `json:"udid,omitempty"`
	// StateDir keeps the full output of each build (default
	// ~/.local/state/xtools-mcp).
	StateDir string `json:"state_dir,omitempty"`
	// Projects by name.
	Projects map[string]*Project `json:"projects"`
	// DeviceControl turns on the tools that act on the phone itself
	// (screenshot, launch through CoreDevice, kill). Absent: off.
	DeviceControl *DeviceControl `json:"device_control,omitempty"`
	// AppStoreConnect turns on the tools that change the projects' apps in
	// App Store Connect (TestFlight, store listing, screenshots). Absent: off.
	AppStoreConnect *AppStoreConnect `json:"app_store_connect,omitempty"`
}

// AppStoreConnect is a team API key (Users and Access, Integrations, Team
// Keys) with the App Manager role or higher.
type AppStoreConnect struct {
	KeyID    string `json:"key_id"`
	IssuerID string `json:"issuer_id"`
	// KeyPath is the AuthKey_<key ID>.p8 file; keep it readable only by
	// the server's user.
	KeyPath string `json:"key_path"`
	// BaseURL is the API's address (default
	// https://api.appstoreconnect.apple.com); for tests.
	BaseURL string `json:"base_url,omitempty"`
}

// DeviceControl configures go-ios, which reaches the phone's developer
// services over a CoreDevice tunnel (iOS 17.4 and newer).
type DeviceControl struct {
	// BundleIDs are other apps launch may start besides the projects'
	// ones, e.g. "com.apple.Preferences".
	BundleIDs []string `json:"bundle_ids,omitempty"`
	// DDIDir holds the developer disk image (default <state_dir>/ddi). A
	// personalized image (a Restore folder with BuildManifest.plist) put
	// there is used; else go-ios downloads one.
	DDIDir string `json:"ddi_dir,omitempty"`
	// StateDir keeps go-ios' host identity (default <state_dir>/go-ios).
	StateDir string `json:"state_dir,omitempty"`
	// TunnelPort is the first local port for the tunnels (default 60105),
	// one per device, on localhost.
	TunnelPort int `json:"tunnel_port,omitempty"`
	// LeaseSeconds is how long a session that acted on a device (tap,
	// launch, run, ...) keeps it after its last action; other sessions
	// get "in use" until then (default 300).
	LeaseSeconds int `json:"lease_seconds,omitempty"`
	// OCRLanguages are tesseract's languages for find and tap_text, such
	// as "eng+deu" (default: eng and deu where installed).
	OCRLanguages string `json:"ocr_languages,omitempty"`
}

type Project struct {
	// Path is the folder with xtool.yml and Package.swift.
	Path string `json:"path"`
	// BundleID defaults to xtool.yml's bundleID.
	BundleID string `json:"bundle_id,omitempty"`
	// InstalledBundleID is the ID on the device, if known (xtool signs as
	// "XTL-<id>.<bundle ID>"). Default: looked up with ideviceinstaller.
	InstalledBundleID string `json:"installed_bundle_id,omitempty"`
	// Process is the app's process name for the logs; defaults to
	// xtool.yml's product.
	Process string `json:"process,omitempty"`
	// PreBuild is a command (program and arguments, no shell) run in the
	// project folder before each xtool build, e.g. to build a static library
	// for iOS that SwiftPM links. In its arguments {sdkroot} becomes the
	// iPhoneOS SDK of xtool's Darwin SDK, {toolset} that SDK's toolset/bin
	// (lipo, strip) and {clang} the clang on the PATH;
	// it also gets SDKROOT and CC. Only the config sets it, never a tool call.
	PreBuild []string `json:"pre_build,omitempty"`
	// AppStore is what appstore_upload needs beyond xtool's build.
	AppStore *AppStoreBuild `json:"app_store,omitempty"`
}

// AppStoreBuild says how to sign a project's build for the App Store.
type AppStoreBuild struct {
	// Entitlements maps each bundle ID of the app (the app and every
	// extension) to its entitlements file in the project, such as Xcode's
	// Config/App.entitlements. $(AppIdentifierPrefix),
	// $(TeamIdentifierPrefix), $(PRODUCT_BUNDLE_IDENTIFIER) and Variables
	// are expanded; aps-environment takes the profile's value.
	Entitlements map[string]string `json:"entitlements"`
	// Variables are other $(NAME)s in the entitlements files.
	Variables map[string]string `json:"variables,omitempty"`
}

func loadConfig(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c Config
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	c.ascFromEnv(os.Getenv)
	return &c, c.normalize()
}

// ascFromEnv takes the App Store Connect key from XTOOLS_MCP_ASC_KEY_ID,
// XTOOLS_MCP_ASC_ISSUER_ID and XTOOLS_MCP_ASC_KEY_PATH where they are set,
// over the config file, so a compose .env can hold them. Any of them turns
// the App Store Connect tools on.
func (c *Config) ascFromEnv(getenv func(string) string) {
	vars := map[string]func(*AppStoreConnect) *string{
		"XTOOLS_MCP_ASC_KEY_ID":    func(a *AppStoreConnect) *string { return &a.KeyID },
		"XTOOLS_MCP_ASC_ISSUER_ID": func(a *AppStoreConnect) *string { return &a.IssuerID },
		"XTOOLS_MCP_ASC_KEY_PATH":  func(a *AppStoreConnect) *string { return &a.KeyPath },
	}
	for name, field := range vars {
		v := strings.TrimSpace(getenv(name))
		if v == "" {
			continue
		}
		if c.AppStoreConnect == nil {
			c.AppStoreConnect = &AppStoreConnect{}
		}
		*field(c.AppStoreConnect) = v
	}
}

func (c *Config) normalize() error {
	if c.Xtool == "" {
		c.Xtool = "xtool"
	}
	if c.Syslog == "" {
		c.Syslog = "idevicesyslog"
	}
	if c.Installer == "" {
		c.Installer = "ideviceinstaller"
	}
	if c.Tesseract == "" {
		c.Tesseract = "tesseract"
	}
	if c.StateDir == "" {
		home, _ := os.UserHomeDir()
		c.StateDir = filepath.Join(home, ".local", "state", "xtools-mcp")
	}
	if dc := c.DeviceControl; dc != nil {
		if dc.DDIDir == "" {
			dc.DDIDir = filepath.Join(c.StateDir, "ddi")
		}
		if dc.StateDir == "" {
			dc.StateDir = filepath.Join(c.StateDir, "go-ios")
		}
		if dc.TunnelPort == 0 {
			dc.TunnelPort = 60105
		}
		if dc.TunnelPort < 1024 || dc.TunnelPort > 65000 {
			return fmt.Errorf("config: device_control.tunnel_port must be 1024 to 65000")
		}
		if dc.LeaseSeconds == 0 {
			dc.LeaseSeconds = 300
		}
		if dc.LeaseSeconds < 10 || dc.LeaseSeconds > 3600 {
			return fmt.Errorf("config: device_control.lease_seconds must be 10 to 3600")
		}
		if !ocrLangs.MatchString(dc.OCRLanguages) {
			return fmt.Errorf("config: device_control.ocr_languages: %q is not like eng+deu", dc.OCRLanguages)
		}
		for _, id := range dc.BundleIDs {
			if !bundleIDPattern.MatchString(id) {
				return fmt.Errorf("config: device_control.bundle_ids: %q is not a bundle ID", id)
			}
		}
	}
	if a := c.AppStoreConnect; a != nil {
		if a.KeyID == "" || a.IssuerID == "" || !filepath.IsAbs(a.KeyPath) {
			return fmt.Errorf("config: app_store_connect needs key_id, issuer_id and an absolute key_path")
		}
		if a.BaseURL == "" {
			a.BaseURL = "https://api.appstoreconnect.apple.com"
		}
	}
	if len(c.Projects) == 0 {
		return fmt.Errorf("config: no projects")
	}
	for name, p := range c.Projects {
		if !validName.MatchString(name) {
			return fmt.Errorf("config: project name %q: use letters, digits, '-', '_' and '.'", name)
		}
		if p == nil || !filepath.IsAbs(p.Path) {
			return fmt.Errorf("config: project %q needs an absolute path", name)
		}
		if len(p.PreBuild) > 0 && p.PreBuild[0] == "" {
			return fmt.Errorf("config: project %q: pre_build needs a program", name)
		}
		if a := p.AppStore; a != nil {
			if len(a.Entitlements) == 0 {
				return fmt.Errorf("config: project %q: app_store.entitlements is empty", name)
			}
			for id, f := range a.Entitlements {
				if !bundleIDPattern.MatchString(id) || !filepath.IsLocal(f) {
					return fmt.Errorf("config: project %q: app_store.entitlements: %q: %q must be a bundle ID and a path in the project", name, id, f)
				}
			}
		}
		yml, err := os.ReadFile(filepath.Join(p.Path, "xtool.yml"))
		if err != nil {
			return fmt.Errorf("config: project %q: %w", name, err)
		}
		if p.BundleID == "" {
			p.BundleID = ymlValue(yml, "bundleID")
		}
		if p.Process == "" {
			p.Process = ymlValue(yml, "product")
		}
		if p.BundleID == "" {
			return fmt.Errorf("config: project %q: no bundle ID (xtool.yml has no bundleID)", name)
		}
	}
	return nil
}

var (
	validName       = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	bundleIDPattern = regexp.MustCompile(`^[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+$`)
	ocrLangs        = regexp.MustCompile(`^([a-z_]{3,16}(\+[a-z_]{3,16})*)?$`)
)

// ymlValue reads a top-level "key: value" from xtool.yml; enough for its
// flat keys, without a YAML library.
func ymlValue(yml []byte, key string) string {
	re := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(key) + `:\s*["']?([^"'#\s]+)`)
	if m := re.FindSubmatch(yml); m != nil {
		return string(m[1])
	}
	return ""
}

func (c *Config) project(name string) (*Project, error) {
	p, ok := c.Projects[name]
	if !ok {
		return nil, fmt.Errorf("no project %q; known: %s", name, strings.Join(c.names(), ", "))
	}
	return p, nil
}

func (c *Config) names() []string {
	var n []string
	for k := range c.Projects {
		n = append(n, k)
	}
	sort.Strings(n)
	return n
}
