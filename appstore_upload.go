/*
 * Copyright (c) 2026 Noah Zeumer
 *
 * Project: xtools-mcp
 * Created: 2026-12-08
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
	"context"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type uploadIn struct {
	Project string `json:"project" jsonschema:"the project name"`
	DryRun  bool   `json:"dry_run,omitempty" jsonschema:"build, sign and pack the .ipa, but do not upload it"`
}

const (
	signTimeout = 10 * time.Minute
	uploadWait  = 10 * time.Minute
)

// appstoreUpload builds the project for release, makes the build what App
// Store Connect accepts, signs it for distribution and uploads it. Apple
// then processes it into a TestFlight build; this tool gives it to no group
// and answers no export compliance question.
func (s *Server) appstoreUpload(ctx context.Context, req *mcp.CallToolRequest, in uploadIn) (*mcp.CallToolResult, any, error) {
	p, err := s.cfg.project(in.Project)
	if err != nil {
		return nil, nil, err
	}
	if p.AppStore == nil {
		return nil, nil, fmt.Errorf("project %q has no app_store settings: the config must map each bundle ID to its entitlements file", in.Project)
	}
	c, app, err := s.ascApp(ctx, in.Project)
	if err != nil {
		return nil, nil, err
	}
	number, err := s.nextBuildNumber(ctx, c, app.ID)
	if err != nil {
		return nil, nil, err
	}
	unlock, err := s.lock("appstore_upload " + in.Project)
	if err != nil {
		return nil, nil, err
	}
	defer unlock()

	r := s.xtool(ctx, req, in.Project, p.Path, buildTimeout, "dev", "build", "--configuration", "release")
	if r.Err != nil || r.Exit != 0 {
		return s.report(in.Project, "release build", r), nil, nil
	}
	yml, err := os.ReadFile(filepath.Join(p.Path, "xtool.yml"))
	if err != nil {
		return nil, nil, err
	}
	product := ymlValue(yml, "product")
	built := filepath.Join(p.Path, "xtool", product+".app")

	// Work on a copy next to xtool's output, where it can be looked at.
	work := filepath.Join(p.Path, "xtool", "AppStore", number)
	if err := os.RemoveAll(work); err != nil {
		return nil, nil, err
	}
	appDir := filepath.Join(work, "Payload", product+".app")
	if err := os.MkdirAll(filepath.Dir(appDir), 0o755); err != nil {
		return nil, nil, err
	}
	if err := copyTree(built, appDir); err != nil {
		return nil, nil, fmt.Errorf("copying the build: %w", err)
	}
	bundles, err := appBundles(appDir)
	if err != nil {
		return nil, nil, err
	}
	var ids []string
	for _, b := range bundles {
		ids = append(ids, b.ID)
		if _, ok := p.AppStore.Entitlements[b.ID]; !ok {
			return nil, nil, fmt.Errorf("the build has %s (%s), which app_store.entitlements does not name", b.ID, cmpOr(b.Rel, "the app"))
		}
	}
	for id := range p.AppStore.Entitlements {
		if !slices.Contains(ids, id) {
			return nil, nil, fmt.Errorf("app_store.entitlements names %s, which the build does not have (it has %s)", id, strings.Join(ids, ", "))
		}
	}
	main := bundles[0]
	if main.ID != p.BundleID {
		return nil, nil, fmt.Errorf("the build's bundle ID is %s, the project's %s", main.ID, p.BundleID)
	}
	version, _ := main.Info["CFBundleShortVersionString"].(string)
	if !versionPattern.MatchString(version) {
		return nil, nil, fmt.Errorf("the app's CFBundleShortVersionString %q is not a version such as 1.2", version)
	}

	sdk, err := iPhoneOSSDK()
	if err != nil {
		return nil, nil, err
	}
	xcode, err := xcodeOf(sdk)
	if err != nil {
		return nil, nil, err
	}
	icon, err := addIcon(main)
	if err != nil {
		return nil, nil, fmt.Errorf("app icon: %w", err)
	}
	if err := main.save(); err != nil {
		return nil, nil, err
	}
	catalogs, err := compileCatalogs(appDir, icon)
	if err != nil {
		return nil, nil, fmt.Errorf("asset catalogs: %w\n%s", err, catalogs)
	}
	// compileCatalogs may have set NSAccentColorName: read the plists again.
	if bundles, err = appBundles(appDir); err != nil {
		return nil, nil, err
	}

	id, err := c.distributionIdentity(ctx, filepath.Join(s.cfg.StateDir, "appstore"))
	if err != nil {
		return nil, nil, err
	}
	var b strings.Builder
	b.WriteString(catalogs)
	if id.Created {
		fmt.Fprintf(&b, "Made the Apple Distribution certificate %s (team %s, until %s); its key is in the state folder.\n", id.CertID, id.Team, id.Expires.Format("2006-01-02"))
	}

	signArgs := []string{"sign", "--pem-file", id.KeyFile, "--pem-file", id.CertFile}
	entDir := filepath.Join(work, "entitlements")
	if err := os.MkdirAll(entDir, 0o755); err != nil {
		return nil, nil, err
	}
	for _, bu := range bundles {
		bu.Info["CFBundleVersion"] = number
		bu.Info["DTXcode"] = xcode.Xcode
		bu.Info["DTXcodeBuild"] = xcode.XcodeBuild
		if err := bu.save(); err != nil {
			return nil, nil, err
		}
		profile, err := c.appStoreProfile(ctx, bu.ID, id.CertID)
		if err != nil {
			return nil, nil, err
		}
		info, err := profileInfo(profile)
		if err != nil {
			return nil, nil, err
		}
		src, err := projectFile(p.Path, p.AppStore.Entitlements[bu.ID], []string{".entitlements", ".plist"}, 1<<20)
		if err != nil {
			return nil, nil, fmt.Errorf("entitlements of %s: %w", bu.ID, err)
		}
		ent, err := entitlementsFor(src, bu.ID, id.Team, p.AppStore.Variables, info)
		if err != nil {
			return nil, nil, err
		}
		entFile := filepath.Join(entDir, bu.ID+".plist")
		if err := os.WriteFile(entFile, ent, 0o644); err != nil {
			return nil, nil, err
		}
		if err := os.WriteFile(filepath.Join(bu.Dir, "embedded.mobileprovision"), profile, 0o644); err != nil {
			return nil, nil, err
		}
		_ = os.RemoveAll(filepath.Join(bu.Dir, "_CodeSignature"))
		scope := ""
		if bu.Rel != "" {
			scope = filepath.ToSlash(bu.Rel) + ":"
		}
		signArgs = append(signArgs, "--entitlements-xml-file", scope+entFile)
	}
	signArgs = append(signArgs, appDir)
	sr := run(ctx, work, signTimeout, nil, "rcodesign", signArgs...)
	if sr.Err != nil || sr.Exit != 0 {
		return nil, nil, fmt.Errorf("rcodesign sign failed (%s):\n%s", exitText(sr), tail(sr.Output, 30))
	}

	ipaPath := filepath.Join(work, product+"-"+number+".ipa")
	if err := zipIPA(filepath.Join(work, "Payload"), ipaPath); err != nil {
		return nil, nil, err
	}
	ipa, err := os.ReadFile(ipaPath)
	if err != nil {
		return nil, nil, err
	}
	sum := md5.Sum(ipa)
	fmt.Fprintf(&b, "%s %s (%s), %d bundles: %s. Xcode keys %s/%s.\n.ipa: %s (%d bytes)\n",
		product, version, number, len(bundles), strings.Join(ids, ", "), xcode.Xcode, xcode.XcodeBuild, ipaPath, len(ipa))
	if in.DryRun {
		b.WriteString("Dry run: not uploaded. The signed app and the entitlements used are next to the .ipa.\n")
		return text(b.String()), nil, nil
	}

	up, err := c.uploadBuild(ctx, app.ID, version, number, filepath.Base(ipaPath), ipa, hex.EncodeToString(sum[:]))
	if err != nil {
		return nil, nil, err
	}
	state, notes, err := c.buildUploadState(ctx, up.ID, uploadWait, 15*time.Second)
	if err != nil {
		return nil, nil, err
	}
	fmt.Fprintf(&b, "Upload %s: %s.\n", up.ID, cmpOr(state, "unknown"))
	for _, n := range notes {
		b.WriteString("- " + n + "\n")
	}
	switch state {
	case "COMPLETE":
		fmt.Fprintf(&b, "Apple now processes build %s; appstore_status shows it, VALID when done. It is in no TestFlight group, and export compliance is not answered.\n", number)
	case "FAILED":
		b.WriteString("Apple turned the upload down; see the errors above.\n")
	default:
		b.WriteString("Apple is still taking the upload; appstore_status shows when the build appears.\n")
	}
	return text(b.String()), nil, nil
}

// nextBuildNumber is the current UTC minute (YYYYMMDDHHMM), which must be
// above every build number the app has.
func (s *Server) nextBuildNumber(ctx context.Context, c *ascClient, appID string) (string, error) {
	number := time.Now().UTC().Format("200601021504")
	builds, err := c.builds(ctx, appID, 50)
	if err != nil {
		return "", err
	}
	n, _ := strconv.ParseUint(number, 10, 64)
	for _, bu := range builds {
		if have, err := strconv.ParseUint(bu.str("version"), 10, 64); err == nil && have >= n {
			return "", fmt.Errorf("the app already has build %d, not below this minute's %s; try again in a minute", have, number)
		}
	}
	return number, nil
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
