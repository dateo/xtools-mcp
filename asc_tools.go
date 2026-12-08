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
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The App Store Connect tools prepare a release up to the point of asking
// Apple for review: that last step stays with a person, in App Store Connect.

func (s *Server) addASCTools(srv *mcp.Server) {
	no, yes := false, true
	mcp.AddTool(srv, &mcp.Tool{Name: "appstore_status", Description: "A project's app in App Store Connect: its newest builds and their processing state, the TestFlight groups, and the App Store versions with their state and languages.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &yes}}, s.appstoreStatus)
	mcp.AddTool(srv, &mcp.Tool{Name: "testflight", Description: "Give a processed build to TestFlight groups and set its What to Test text. Ask the person which groups every time. A group that does not exist is created only with new_group (internal or external) and the testers the person names. External testers get the build after Apple's beta review, which this tool does not request. Apple's API cannot add a build to an internal group: an internal group gets every build or a person adds it in App Store Connect; internal groups created here get every build.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true, DestructiveHint: &no, OpenWorldHint: &yes}}, s.testflight)
	mcp.AddTool(srv, &mcp.Tool{Name: "appstore_listing", Description: "Set the App Store listing of a version in preparation, creating the version if needed: description, keywords, promotional text, what's new, support and marketing URLs per language, the copyright, and the build. Fields left out stay as they are. Does not submit for review.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true, DestructiveHint: &no, OpenWorldHint: &yes}}, s.appstoreListing)
	mcp.AddTool(srv, &mcp.Tool{Name: "appstore_screenshots", Description: "Upload screenshots (PNG or JPEG files in the project folder) for one language and display type of a version in preparation, in the order given. replace removes that set's current screenshots first.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &yes, OpenWorldHint: &yes}}, s.appstoreScreenshots)
	mcp.AddTool(srv, &mcp.Tool{Name: "appstore_upload", Description: "Build a project for release, sign it for the App Store and upload it to App Store Connect as a new build (build number: the UTC minute, YYYYMMDDHHMM). Adds the app icon catalog and Xcode's version keys that xtool leaves out, and signs with an Apple Distribution certificate and App Store profiles it makes and keeps (never revoking one). The build goes to no TestFlight group, and export compliance is not answered. dry_run stops before the upload.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &no, OpenWorldHint: &yes}}, s.appstoreUpload)
	mcp.AddTool(srv, &mcp.Tool{Name: "export_compliance", Description: "Record a build's export compliance answers in App Store Connect, so TestFlight testers can install it. The answers are the app owner's legal statement: ask the person for each of them every time, and never assume one. With non-exempt encryption, a matching encryption declaration of the app is reused or made. The French store needs documents this tool does not upload.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true, DestructiveHint: &no, OpenWorldHint: &yes}}, s.exportCompliance)
}

type appstoreStatusIn struct {
	Project string `json:"project" jsonschema:"the project name"`
}

type testflightIn struct {
	Project  string   `json:"project" jsonschema:"the project name"`
	Build    string   `json:"build,omitempty" jsonschema:"the build number (CFBundleVersion); default: the newest processed build"`
	Groups   []string `json:"groups,omitempty" jsonschema:"TestFlight group names, as appstore_status lists them; ask the person which ones"`
	NewGroup string   `json:"new_group,omitempty" jsonschema:"internal or external: create the named groups that do not exist yet as this kind (internal ones get every build); only when the person said so"`
	Testers  []string `json:"testers,omitempty" jsonschema:"emails of testers to put into groups this call creates (internal: App Store Connect users)"`
	WhatsNew string   `json:"whats_new,omitempty" jsonschema:"What to Test text, up to 4000 characters"`
	Locale   string   `json:"locale,omitempty" jsonschema:"the language of whats_new (default en-US)"`
}

type listingIn struct {
	Project         string `json:"project" jsonschema:"the project name"`
	Version         string `json:"version" jsonschema:"the App Store version, e.g. 1.2 (CFBundleShortVersionString)"`
	Locale          string `json:"locale,omitempty" jsonschema:"the language, e.g. en-US or de-DE (default en-US)"`
	Description     string `json:"description,omitempty" jsonschema:"up to 4000 characters"`
	Keywords        string `json:"keywords,omitempty" jsonschema:"comma-separated, up to 100 characters"`
	PromotionalText string `json:"promotional_text,omitempty" jsonschema:"up to 170 characters"`
	WhatsNew        string `json:"whats_new,omitempty" jsonschema:"release notes; not for the app's first version"`
	SupportURL      string `json:"support_url,omitempty"`
	MarketingURL    string `json:"marketing_url,omitempty"`
	Copyright       string `json:"copyright,omitempty" jsonschema:"e.g. 2026 Example GmbH"`
	Build           string `json:"build,omitempty" jsonschema:"a processed build number to attach to the version"`
}

type screenshotsIn struct {
	Project     string   `json:"project" jsonschema:"the project name"`
	Version     string   `json:"version" jsonschema:"the App Store version in preparation"`
	Locale      string   `json:"locale,omitempty" jsonschema:"the language (default en-US)"`
	DisplayType string   `json:"display_type" jsonschema:"Apple's screenshot display type, e.g. APP_IPHONE_67 (6.7 and 6.9 inch) or APP_IPAD_PRO_3GEN_129"`
	Files       []string `json:"files" jsonschema:"paths relative to the project folder, up to 10"`
	Replace     bool     `json:"replace,omitempty" jsonschema:"remove the set's current screenshots first"`
}

var imageExts = []string{".png", ".jpg", ".jpeg"}

var emailPattern = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)

var (
	localePattern      = regexp.MustCompile(`^[a-z]{2,3}(-[A-Za-z0-9]{2,8})*$`)
	versionPattern     = regexp.MustCompile(`^[0-9]+(\.[0-9]+){0,2}$`)
	buildPattern       = regexp.MustCompile(`^[0-9]+(\.[0-9]+){0,2}$`)
	displayTypePattern = regexp.MustCompile(`^APP_[A-Z0-9_]+$`)
)

// asc returns the API client, made on first use from the configured key.
func (s *Server) asc() (*ascClient, error) {
	s.ascOnce.Do(func() { s.ascC, s.ascErr = newASCClient(s.cfg.AppStoreConnect) })
	return s.ascC, s.ascErr
}

// ascApp is the project's app record and the client to change it with.
func (s *Server) ascApp(ctx context.Context, project string) (*ascClient, resource, error) {
	p, err := s.cfg.project(project)
	if err != nil {
		return nil, resource{}, err
	}
	c, err := s.asc()
	if err != nil {
		return nil, resource{}, err
	}
	app, err := c.app(ctx, p.BundleID)
	return c, app, err
}

func locale(l string) (string, error) {
	if l == "" {
		return "en-US", nil
	}
	if !localePattern.MatchString(l) {
		return "", fmt.Errorf("locale %q: use a code such as en-US", l)
	}
	return l, nil
}

func (s *Server) appstoreStatus(ctx context.Context, req *mcp.CallToolRequest, in appstoreStatusIn) (*mcp.CallToolResult, any, error) {
	c, app, err := s.ascApp(ctx, in.Project)
	if err != nil {
		return nil, nil, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "App: %s (%s, ID %s)\n", app.str("name"), app.str("bundleId"), app.ID)

	builds, err := c.builds(ctx, app.ID, 8)
	if err != nil {
		return nil, nil, err
	}
	b.WriteString("\nBuilds (newest first):\n")
	if len(builds) == 0 {
		b.WriteString("- none uploaded\n")
	}
	for _, x := range builds {
		expired := ""
		if v, _ := x.Attributes["expired"].(bool); v {
			expired = ", expired"
		}
		compliance := "export compliance unanswered"
		if v, ok := x.Attributes["usesNonExemptEncryption"].(bool); ok {
			compliance = fmt.Sprintf("non-exempt encryption %v", v)
		}
		testflight := ""
		var detail resource
		if err := c.do(ctx, http.MethodGet, "/v1/builds/"+x.ID+"/buildBetaDetail", nil, nil, &detail); err == nil && detail.str("internalBuildState") != "" {
			testflight = ", TestFlight internal " + detail.str("internalBuildState")
		}
		fmt.Fprintf(&b, "- %s: %s, uploaded %s%s; %s%s\n", x.str("version"), x.str("processingState"), x.str("uploadedDate"), expired, compliance, testflight)
	}

	groups, err := c.list(ctx, "/v1/apps/"+app.ID+"/betaGroups", url.Values{"limit": {"50"}})
	if err != nil {
		return nil, nil, err
	}
	b.WriteString("\nTestFlight groups:\n")
	if len(groups) == 0 {
		b.WriteString("- none\n")
	}
	for _, g := range groups {
		kind := "external"
		if v, _ := g.Attributes["isInternalGroup"].(bool); v {
			kind = "internal"
			if all, _ := g.Attributes["hasAccessToAllBuilds"].(bool); all {
				kind += ", gets every build"
			}
		}
		var testers []string
		if ts, err := c.list(ctx, "/v1/betaGroups/"+g.ID+"/betaTesters", url.Values{"limit": {"200"}}); err == nil {
			for _, t := range ts {
				testers = append(testers, t.str("email"))
			}
		}
		fmt.Fprintf(&b, "- %s (%s); testers: %s\n", g.str("name"), kind, orDash(strings.Join(testers, ", ")))
	}

	// Internal groups take only App Store Connect users; listing them needs
	// an Admin key, so a refusal is left out.
	if users, err := c.list(ctx, "/v1/users", url.Values{"limit": {"200"}}); err == nil && len(users) > 0 {
		b.WriteString("\nApp Store Connect users (possible internal testers):\n")
		for _, u := range users {
			roles, _ := json.Marshal(u.Attributes["roles"])
			fmt.Fprintf(&b, "- %s %s <%s> %s\n", u.str("firstName"), u.str("lastName"), u.str("username"), roles)
		}
	}

	versions, err := c.list(ctx, "/v1/apps/"+app.ID+"/appStoreVersions", url.Values{"filter[platform]": {"IOS"}, "limit": {"5"}})
	if err != nil {
		return nil, nil, err
	}
	b.WriteString("\nApp Store versions:\n")
	if len(versions) == 0 {
		b.WriteString("- none\n")
	}
	for _, v := range versions {
		state := v.str("appVersionState")
		if state == "" {
			state = v.str("appStoreState")
		}
		ls, err := c.list(ctx, "/v1/appStoreVersions/"+v.ID+"/appStoreVersionLocalizations", url.Values{"limit": {"50"}})
		var langs []string
		for _, l := range ls {
			langs = append(langs, l.str("locale"))
		}
		if err != nil {
			langs = []string{"(" + err.Error() + ")"}
		}
		fmt.Fprintf(&b, "- %s: %s; languages: %s\n", v.str("versionString"), state, orDash(strings.Join(langs, ", ")))
	}
	b.WriteString("\nSubmitting for review is done by a person in App Store Connect.\n")
	return text(b.String()), nil, nil
}

func (s *Server) testflight(ctx context.Context, req *mcp.CallToolRequest, in testflightIn) (*mcp.CallToolResult, any, error) {
	if in.Build != "" && !buildPattern.MatchString(in.Build) {
		return nil, nil, fmt.Errorf("build %q: give the build number, e.g. 202612081200", in.Build)
	}
	if len(in.Groups) == 0 && in.WhatsNew == "" {
		return nil, nil, fmt.Errorf("give groups, whats_new or both")
	}
	if in.NewGroup != "" && in.NewGroup != "internal" && in.NewGroup != "external" {
		return nil, nil, fmt.Errorf("new_group must be internal or external")
	}
	for _, t := range in.Testers {
		if !emailPattern.MatchString(t) {
			return nil, nil, fmt.Errorf("tester %q is not an email address", t)
		}
	}
	if len(in.WhatsNew) > 4000 {
		return nil, nil, fmt.Errorf("whats_new is longer than 4000 characters")
	}
	loc, err := locale(in.Locale)
	if err != nil {
		return nil, nil, err
	}
	c, app, err := s.ascApp(ctx, in.Project)
	if err != nil {
		return nil, nil, err
	}
	build, err := c.build(ctx, app.ID, in.Build)
	if err != nil {
		return nil, nil, err
	}
	if st := build.str("processingState"); st != "VALID" {
		return nil, nil, fmt.Errorf("build %s is %s, not processed yet; try again later", build.str("version"), st)
	}
	var done []string

	if in.WhatsNew != "" {
		ls, err := c.list(ctx, "/v1/builds/"+build.ID+"/betaBuildLocalizations", url.Values{"limit": {"50"}})
		if err != nil {
			return nil, nil, err
		}
		id := ""
		for _, l := range ls {
			if l.str("locale") == loc {
				id = l.ID
			}
		}
		if id != "" {
			err = c.update(ctx, resource{Type: "betaBuildLocalizations", ID: id, Attributes: map[string]any{"whatsNew": in.WhatsNew}})
		} else {
			_, err = c.create(ctx, resource{Type: "betaBuildLocalizations", Attributes: map[string]any{"locale": loc, "whatsNew": in.WhatsNew},
				Relationships: map[string]json.RawMessage{"build": rel("builds", build.ID)}})
		}
		if err != nil {
			return nil, nil, err
		}
		done = append(done, "What to Test ("+loc+") set")
	}

	if len(in.Groups) > 0 {
		groups, err := c.list(ctx, "/v1/apps/"+app.ID+"/betaGroups", url.Values{"limit": {"50"}})
		if err != nil {
			return nil, nil, err
		}
		byName := map[string]resource{}
		var names []string
		for _, g := range groups {
			byName[g.str("name")] = g
			names = append(names, g.str("name"))
		}
		for _, n := range in.Groups {
			if _, ok := byName[n]; !ok && in.NewGroup == "" {
				return nil, nil, fmt.Errorf("no TestFlight group %q; the app has: %s. Ask the person whether to create it (new_group internal or external, and its testers)", n, orDash(strings.Join(names, ", ")))
			}
		}
		for _, n := range in.Groups {
			g, ok := byName[n]
			if !ok {
				g, err = c.createBetaGroup(ctx, app.ID, n, in.NewGroup == "internal", in.Testers)
				if err != nil {
					return nil, nil, err
				}
				done = append(done, fmt.Sprintf("created the %s group %s with %d tester(s)", in.NewGroup, n, len(in.Testers)))
			}
			// Apple's API adds builds only to external groups: both sides of
			// the relationship answer 422 "Cannot add internal group to a
			// build". An internal group gets builds by having every build.
			if internal, _ := g.Attributes["isInternalGroup"].(bool); internal {
				if all, _ := g.Attributes["hasAccessToAllBuilds"].(bool); all {
					done = append(done, n+" (internal) has every build already")
				} else {
					done = append(done, "NOT added to "+n+": Apple's API does not add builds to internal groups; a person adds it in App Store Connect")
				}
				continue
			}
			if err := c.do(ctx, http.MethodPost, "/v1/betaGroups/"+g.ID+"/relationships/builds", nil, map[string][]ref{"data": {{"builds", build.ID}}}, nil); err != nil {
				done = append(done, fmt.Sprintf("NOT added to %s: %v", n, err))
			} else {
				done = append(done, "added to "+n+" (external: testers get it after Apple's beta review)")
			}
		}
		var detail resource
		if err := c.do(ctx, http.MethodGet, "/v1/builds/"+build.ID+"/buildBetaDetail", nil, nil, &detail); err == nil {
			done = append(done, "TestFlight internal "+detail.str("internalBuildState"))
		}
	}
	return text(fmt.Sprintf("Build %s: %s.", build.str("version"), strings.Join(done, "; "))), nil, nil
}

func (s *Server) appstoreListing(ctx context.Context, req *mcp.CallToolRequest, in listingIn) (*mcp.CallToolResult, any, error) {
	if !versionPattern.MatchString(in.Version) {
		return nil, nil, fmt.Errorf("version %q: use a version such as 1.2 or 1.2.3", in.Version)
	}
	if in.Build != "" && !buildPattern.MatchString(in.Build) {
		return nil, nil, fmt.Errorf("build %q: give the build number", in.Build)
	}
	loc, err := locale(in.Locale)
	if err != nil {
		return nil, nil, err
	}
	for name, u := range map[string]string{"support_url": in.SupportURL, "marketing_url": in.MarketingURL} {
		if u != "" && !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") {
			return nil, nil, fmt.Errorf("%s must be an http(s) URL", name)
		}
	}
	fields := map[string]any{}
	for k, v := range map[string]string{"description": in.Description, "keywords": in.Keywords, "promotionalText": in.PromotionalText,
		"whatsNew": in.WhatsNew, "supportUrl": in.SupportURL, "marketingUrl": in.MarketingURL} {
		if v != "" {
			fields[k] = v
		}
	}
	c, app, err := s.ascApp(ctx, in.Project)
	if err != nil {
		return nil, nil, err
	}
	v, created, err := c.editableVersion(ctx, app.ID, in.Version)
	if err != nil {
		return nil, nil, err
	}
	var done []string
	if created {
		done = append(done, "created version "+in.Version)
	}
	if in.Copyright != "" {
		if err := c.update(ctx, resource{Type: "appStoreVersions", ID: v.ID, Attributes: map[string]any{"copyright": in.Copyright}}); err != nil {
			return nil, nil, err
		}
		done = append(done, "copyright set")
	}
	if in.Build != "" {
		b, err := c.build(ctx, app.ID, in.Build)
		if err != nil {
			return nil, nil, err
		}
		if err := c.do(ctx, http.MethodPatch, "/v1/appStoreVersions/"+v.ID+"/relationships/build", nil, map[string]ref{"data": {"builds", b.ID}}, nil); err != nil {
			return nil, nil, err
		}
		done = append(done, "build "+in.Build+" attached")
	}
	if len(fields) > 0 {
		l, err := c.localization(ctx, v.ID, loc)
		if err != nil {
			return nil, nil, err
		}
		if err := c.update(ctx, resource{Type: "appStoreVersionLocalizations", ID: l.ID, Attributes: fields}); err != nil {
			return nil, nil, err
		}
		var keys []string
		for k := range fields {
			keys = append(keys, k)
		}
		done = append(done, loc+": "+strings.Join(slices.Sorted(slices.Values(keys)), ", "))
	}
	if len(done) == 0 {
		return text("Version " + in.Version + " exists; nothing to change."), nil, nil
	}
	return text("Version " + in.Version + ": " + strings.Join(done, "; ") + ". Submit it for review in App Store Connect when it is ready."), nil, nil
}

func (s *Server) appstoreScreenshots(ctx context.Context, req *mcp.CallToolRequest, in screenshotsIn) (*mcp.CallToolResult, any, error) {
	if !versionPattern.MatchString(in.Version) {
		return nil, nil, fmt.Errorf("version %q: use a version such as 1.2", in.Version)
	}
	if !displayTypePattern.MatchString(in.DisplayType) {
		return nil, nil, fmt.Errorf("display_type %q: use Apple's name, e.g. APP_IPHONE_67", in.DisplayType)
	}
	if len(in.Files) == 0 || len(in.Files) > 10 {
		return nil, nil, fmt.Errorf("give 1 to 10 files")
	}
	loc, err := locale(in.Locale)
	if err != nil {
		return nil, nil, err
	}
	p, err := s.cfg.project(in.Project)
	if err != nil {
		return nil, nil, err
	}
	type file struct {
		name string
		data []byte
		md5  string
	}
	var files []file
	for _, f := range in.Files {
		data, err := projectFile(p.Path, f, imageExts, 20<<20)
		if err != nil {
			return nil, nil, err
		}
		sum := md5.Sum(data)
		files = append(files, file{filepath.Base(f), data, hex.EncodeToString(sum[:])})
	}

	c, app, err := s.ascApp(ctx, in.Project)
	if err != nil {
		return nil, nil, err
	}
	vs, err := c.list(ctx, "/v1/apps/"+app.ID+"/appStoreVersions", url.Values{"filter[platform]": {"IOS"}, "filter[versionString]": {in.Version}})
	if err != nil {
		return nil, nil, err
	}
	if len(vs) == 0 {
		return nil, nil, fmt.Errorf("no App Store version %s; create it with appstore_listing first", in.Version)
	}
	l, err := c.localization(ctx, vs[0].ID, loc)
	if err != nil {
		return nil, nil, err
	}
	set, err := c.screenshotSet(ctx, l.ID, in.DisplayType)
	if err != nil {
		return nil, nil, err
	}
	removed := 0
	if in.Replace {
		old, err := c.list(ctx, "/v1/appScreenshotSets/"+set.ID+"/appScreenshots", url.Values{"limit": {"50"}})
		if err != nil {
			return nil, nil, err
		}
		for _, o := range old {
			if err := c.do(ctx, http.MethodDelete, "/v1/appScreenshots/"+o.ID, nil, nil, nil); err != nil {
				return nil, nil, err
			}
			removed++
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Version %s, %s, %s", in.Version, loc, in.DisplayType)
	if in.Replace {
		fmt.Fprintf(&b, " (removed %d)", removed)
	}
	b.WriteString(":\n")
	for _, f := range files {
		if _, err := c.uploadScreenshot(ctx, set.ID, f.name, f.data, f.md5); err != nil {
			fmt.Fprintf(&b, "- %s: %v\n", f.name, err)
			return text(b.String()), nil, fmt.Errorf("upload stopped at %s: %w", f.name, err)
		}
		fmt.Fprintf(&b, "- %s: uploaded; Apple checks its size and processes it\n", f.name)
	}
	return text(b.String()), nil, nil
}

// projectFile reads a screenshot inside the project folder: a relative
// path that stays inside it, also after symlinks, PNG or JPEG, at most 20 MB.
func projectFile(root, rel string, exts []string, maxSize int64) ([]byte, error) {
	if !filepath.IsLocal(rel) {
		return nil, fmt.Errorf("%s: give a path inside the project folder", rel)
	}
	if !slices.Contains(exts, strings.ToLower(filepath.Ext(rel))) {
		return nil, fmt.Errorf("%s: only %s files", rel, strings.Join(exts, ", "))
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	real, err := filepath.EvalSymlinks(filepath.Join(root, rel))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", rel, err)
	}
	if r, err := filepath.Rel(realRoot, real); err != nil || !filepath.IsLocal(r) {
		return nil, fmt.Errorf("%s: leads outside the project folder", rel)
	}
	st, err := os.Stat(real)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > maxSize {
		return nil, fmt.Errorf("%s: not a file of at most %d KB", rel, maxSize>>10)
	}
	return os.ReadFile(real)
}
