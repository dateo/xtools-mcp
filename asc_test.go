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
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// fakeASC is a small App Store Connect: one app, two builds, two groups,
// one version, and a blob store for screenshot parts. It records every
// request as "METHOD path".
type fakeASC struct {
	t     *testing.T
	key   *ecdsa.PublicKey
	mu    sync.Mutex
	calls []string
	blobs map[string][]byte
	srv   *httptest.Server
}

func (f *fakeASC) handler(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	f.mu.Unlock()
	if strings.HasPrefix(r.URL.Path, "/blob/") {
		b, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.blobs[r.URL.Path] = b
		f.mu.Unlock()
		return
	}
	if !f.validToken(r.Header.Get("Authorization")) {
		w.WriteHeader(401)
		io.WriteString(w, `{"errors":[{"code":"NOT_AUTHORIZED","detail":"bad token"}]}`)
		return
	}
	data := func(v string) { io.WriteString(w, `{"data":`+v+`}`) }
	switch r.Method + " " + r.URL.Path {
	case "GET /v1/apps":
		data(`[{"type":"apps","id":"app1","attributes":{"name":"Example","bundleId":"` + r.URL.Query().Get("filter[bundleId]") + `"}}]`)
	case "GET /v1/builds":
		data(`[{"type":"builds","id":"b2","attributes":{"version":"202612081200","processingState":"VALID","uploadedDate":"2026-12-08T12:00:00Z"}}]`)
	case "GET /v1/apps/app1/betaGroups":
		data(`[{"type":"betaGroups","id":"g1","attributes":{"name":"Team","isInternalGroup":true,"hasAccessToAllBuilds":true}},{"type":"betaGroups","id":"g2","attributes":{"name":"Friends","isInternalGroup":false}},{"type":"betaGroups","id":"g3","attributes":{"name":"Few","isInternalGroup":true,"hasAccessToAllBuilds":false}}]`)
	case "GET /v1/builds/b2/betaBuildLocalizations":
		data(`[]`)
	case "POST /v1/betaBuildLocalizations", "POST /v1/appStoreVersionLocalizations", "POST /v1/appScreenshotSets":
		var in struct{ Data resource }
		json.NewDecoder(r.Body).Decode(&in)
		in.Data.ID = "new-" + in.Data.Type
		b, _ := json.Marshal(in.Data)
		w.WriteHeader(201)
		data(string(b))
	case "POST /v1/betaGroups/g1/relationships/builds", "POST /v1/betaGroups/g3/relationships/builds",
		"POST /v1/builds/b2/relationships/betaGroups":
		w.WriteHeader(422) // like Apple, for an internal group, from either side
		io.WriteString(w, `{"errors":[{"code":"ENTITY_ERROR","detail":"Cannot add internal group to a build"}]}`)
	case "POST /v1/betaGroups/g2/relationships/builds",
		"POST /v1/betaGroups/new-betaGroups/relationships/betaTesters":
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.calls[len(f.calls)-1] += " " + string(body)
		f.mu.Unlock()
		w.WriteHeader(204)
	case "POST /v1/betaGroups", "POST /v1/betaTesters":
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.calls[len(f.calls)-1] += " " + string(body)
		f.mu.Unlock()
		var in struct{ Data resource }
		json.Unmarshal(body, &in)
		in.Data.ID = "new-" + in.Data.Type
		b, _ := json.Marshal(in.Data)
		w.WriteHeader(201)
		data(string(b))
	case "GET /v1/betaGroups/g1/betaTesters":
		data(`[{"type":"betaTesters","id":"t1","attributes":{"email":"anna@example.com"}}]`)
	case "GET /v1/users":
		data(`[{"type":"users","id":"u1","attributes":{"firstName":"Anna","lastName":"Example","username":"anna@example.com","roles":["ADMIN"]}}]`)
	case "GET /v1/betaTesters":
		if r.URL.Query().Get("filter[email]") == "known@example.com" {
			data(`[{"type":"betaTesters","id":"t1"}]`)
		} else {
			data(`[]`)
		}
	case "GET /v1/builds/b2/buildBetaDetail":
		data(`{"type":"buildBetaDetails","id":"d","attributes":{"internalBuildState":"IN_BETA_TESTING"}}`)
	case "GET /v1/apps/app1/appStoreVersions":
		data(`[{"type":"appStoreVersions","id":"v1","attributes":{"versionString":"1.0","appVersionState":"PREPARE_FOR_SUBMISSION"}}]`)
	case "GET /v1/appStoreVersions/v1/appStoreVersionLocalizations":
		data(`[{"type":"appStoreVersionLocalizations","id":"l1","attributes":{"locale":"en-US"}}]`)
	case "PATCH /v1/appStoreVersionLocalizations/l1", "PATCH /v1/appStoreVersions/v1", "PATCH /v1/appStoreVersions/v1/relationships/build",
		"PATCH /v1/appScreenshots/s1":
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.calls[len(f.calls)-1] += " " + string(body)
		f.mu.Unlock()
		w.WriteHeader(200)
	case "GET /v1/appStoreVersionLocalizations/l1/appScreenshotSets":
		data(`[]`)
	case "POST /v1/appScreenshots":
		w.WriteHeader(201)
		data(`{"type":"appScreenshots","id":"s1","attributes":{"uploadOperations":[` +
			`{"method":"PUT","url":"` + f.srv.URL + `/blob/a","offset":0,"length":3,"requestHeaders":[{"name":"Content-Type","value":"image/png"}]},` +
			`{"method":"PUT","url":"` + f.srv.URL + `/blob/b","offset":3,"length":2}]}}`)
	default:
		w.WriteHeader(404)
		io.WriteString(w, `{"errors":[{"code":"NOT_FOUND","detail":"no `+r.URL.Path+`"}]}`)
	}
}

// validToken checks the JWT's ES256 signature and claims.
func (f *fakeASC) validToken(h string) bool {
	parts := strings.Split(strings.TrimPrefix(h, "Bearer "), ".")
	if len(parts) != 3 {
		return false
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(sig) != 64 {
		return false
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(f.key, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		return false
	}
	var hdr, claims map[string]any
	hb, _ := base64.RawURLEncoding.DecodeString(parts[0])
	cb, _ := base64.RawURLEncoding.DecodeString(parts[1])
	json.Unmarshal(hb, &hdr)
	json.Unmarshal(cb, &claims)
	return hdr["kid"] == "KEY123" && hdr["alg"] == "ES256" && claims["iss"] == "issuer-1" && claims["aud"] == "appstoreconnect-v1"
}

func newFakeASC(t *testing.T) (*Server, *fakeASC, string) {
	t.Helper()
	cfg, _ := fakeTools(t, "")
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKCS8PrivateKey(priv)
	keyPath := filepath.Join(t.TempDir(), "AuthKey_KEY123.p8")
	os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o600)
	f := &fakeASC{t: t, key: &priv.PublicKey, blobs: map[string][]byte{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.handler))
	t.Cleanup(f.srv.Close)
	cfg.AppStoreConnect = &AppStoreConnect{KeyID: "KEY123", IssuerID: "issuer-1", KeyPath: keyPath, BaseURL: f.srv.URL}
	if err := cfg.normalize(); err != nil {
		t.Fatal(err)
	}
	return newServer(cfg), f, cfg.Projects["app"].Path
}

func (f *fakeASC) called(want string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if strings.HasPrefix(c, want) {
			return true
		}
	}
	return false
}

func TestTestflightSetsWhatsNewAndGroups(t *testing.T) {
	s, f, _ := newFakeASC(t)
	res, _, err := s.testflight(context.Background(), nil, testflightIn{Project: "app", Groups: []string{"Team", "Friends", "Few"}, WhatsNew: "Try pairing"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"POST /v1/betaBuildLocalizations", "POST /v1/betaGroups/g2/relationships/builds"} {
		if !f.called(want) {
			t.Errorf("not called: %s; calls: %v", want, f.calls)
		}
	}
	for _, no := range []string{"POST /v1/betaGroups/g1/relationships/builds", "POST /v1/betaGroups/g3/relationships/builds", "POST /v1/builds/b2/relationships/betaGroups"} {
		if f.called(no) {
			t.Errorf("posted %s; Apple answers 422 for internal groups", no)
		}
	}
	out := res.Content[0].(*mcp.TextContent).Text
	for _, want := range []string{"Team (internal) has every build already", "NOT added to Few: Apple's API does not add builds to internal groups", "TestFlight internal IN_BETA_TESTING"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in: %s", want, out)
		}
	}
	if out := res.Content[0].(*mcp.TextContent).Text; !strings.Contains(out, "TestFlight internal IN_BETA_TESTING") {
		t.Errorf("result: %s", out)
	}
	if out := res.Content[0].(*mcp.TextContent).Text; !strings.Contains(out, "Friends (external") {
		t.Errorf("result does not mention the external group's review: %s", out)
	}

	_, _, err = s.testflight(context.Background(), nil, testflightIn{Project: "app", Groups: []string{"Nobody"}})
	if err == nil || !strings.Contains(err.Error(), "Team, Friends") || !strings.Contains(err.Error(), "new_group") {
		t.Errorf("unknown group: want the list of groups and how to create one, got %v", err)
	}
}

func TestListingPatchesOnlyGivenFields(t *testing.T) {
	s, f, _ := newFakeASC(t)
	_, _, err := s.appstoreListing(context.Background(), nil, listingIn{Project: "app", Version: "1.0", Description: "A turtle.", Keywords: "vpn,pairing", Build: "202612081200"})
	if err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	var patch string
	for _, c := range f.calls {
		if strings.HasPrefix(c, "PATCH /v1/appStoreVersionLocalizations/l1") {
			patch = c
		}
	}
	if !strings.Contains(patch, `"description":"A turtle."`) || !strings.Contains(patch, `"keywords":"vpn,pairing"`) || strings.Contains(patch, "whatsNew") {
		t.Errorf("localization patch: %q", patch)
	}
	found := false
	for _, c := range f.calls {
		found = found || strings.HasPrefix(c, "PATCH /v1/appStoreVersions/v1/relationships/build") && strings.Contains(c, `"id":"b2"`)
	}
	if !found {
		t.Errorf("build not attached: %v", f.calls)
	}
}

func TestScreenshotsUploadPartsAndCommit(t *testing.T) {
	s, f, proj := newFakeASC(t)
	os.WriteFile(filepath.Join(proj, "shot.png"), []byte("hello"), 0o644)
	_, _, err := s.appstoreScreenshots(context.Background(), nil, screenshotsIn{Project: "app", Version: "1.0", DisplayType: "APP_IPHONE_67", Files: []string{"shot.png"}})
	if err != nil {
		t.Fatal(err)
	}
	if string(f.blobs["/blob/a"]) != "hel" || string(f.blobs["/blob/b"]) != "lo" {
		t.Errorf("parts: %q %q", f.blobs["/blob/a"], f.blobs["/blob/b"])
	}
	// MD5 of "hello".
	if !f.called(`PATCH /v1/appScreenshots/s1 {"data":{"type":"appScreenshots","id":"s1","attributes":{"sourceFileChecksum":"5d41402abc4b2a76b9719d911017c592","uploaded":true}}}`) {
		t.Errorf("commit missing: %v", f.calls)
	}
}

func TestScreenshotFilesStayInProject(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "x.png"), []byte("x"), 0o644)
	os.Symlink(filepath.Join(outside, "x.png"), filepath.Join(root, "link.png"))
	os.WriteFile(filepath.Join(root, "notes.txt"), []byte("x"), 0o644)
	for _, rel := range []string{"../x.png", filepath.Join(outside, "x.png"), "link.png", "notes.txt"} {
		if _, err := projectFile(root, rel, imageExts, 20<<20); err == nil {
			t.Errorf("%s: read, want refused", rel)
		}
	}
}

func TestBadTokenIsReported(t *testing.T) {
	s, f, _ := newFakeASC(t)
	other, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	f.key = &other.PublicKey // the server now trusts another key
	_, _, err := s.appstoreStatus(context.Background(), nil, appstoreStatusIn{Project: "app"})
	if err == nil || !strings.Contains(err.Error(), "HTTP 401") || !strings.Contains(err.Error(), "bad token") {
		t.Errorf("got %v", err)
	}
}

func TestASCFromEnv(t *testing.T) {
	env := map[string]string{"XTOOLS_MCP_ASC_ISSUER_ID": " issuer-env ", "XTOOLS_MCP_ASC_KEY_ID": "ENVKEY"}
	c := &Config{AppStoreConnect: &AppStoreConnect{KeyID: "FILEKEY", IssuerID: "", KeyPath: "/keys/a.p8"}}
	c.ascFromEnv(func(k string) string { return env[k] })
	if a := c.AppStoreConnect; a.KeyID != "ENVKEY" || a.IssuerID != "issuer-env" || a.KeyPath != "/keys/a.p8" {
		t.Errorf("got %+v", *a)
	}
	none := &Config{}
	none.ascFromEnv(func(string) string { return "" })
	if none.AppStoreConnect != nil {
		t.Error("no variables set: the tools must stay off")
	}
}

func TestTestflightCreatesAnInternalGroupWithTesters(t *testing.T) {
	s, f, _ := newFakeASC(t)
	res, _, err := s.testflight(context.Background(), nil, testflightIn{Project: "app", Groups: []string{"Phones"}, NewGroup: "internal", Testers: []string{"known@example.com", "new@example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`POST /v1/betaGroups {"data":{"type":"betaGroups","attributes":{"hasAccessToAllBuilds":true,"isInternalGroup":true,"name":"Phones"}`,
		`POST /v1/betaGroups/new-betaGroups/relationships/betaTesters {"data":[{"type":"betaTesters","id":"t1"}]}`,
		`POST /v1/betaTesters {"data":{"type":"betaTesters","attributes":{"email":"new@example.com"}`,
	} {
		if !f.called(want) {
			t.Errorf("not called: %s; calls: %v", want, f.calls)
		}
	}
	if out := res.Content[0].(*mcp.TextContent).Text; !strings.Contains(out, "created the internal group Phones with 2 tester(s)") || !strings.Contains(out, "Phones (internal) has every build already") {
		t.Errorf("result: %s", out)
	}
	if _, _, err := s.testflight(context.Background(), nil, testflightIn{Project: "app", Groups: []string{"X"}, NewGroup: "public"}); err == nil {
		t.Error("new_group public accepted")
	}
	if _, _, err := s.testflight(context.Background(), nil, testflightIn{Project: "app", Groups: []string{"X"}, NewGroup: "internal", Testers: []string{"nope"}}); err == nil {
		t.Error("a tester without an email address accepted")
	}
}

func TestStatusListsGroupTestersAndUsers(t *testing.T) {
	s, _, _ := newFakeASC(t)
	res, _, err := s.appstoreStatus(context.Background(), nil, appstoreStatusIn{Project: "app"})
	if err != nil {
		t.Fatal(err)
	}
	text := res.Content[0].(*mcp.TextContent).Text
	for _, want := range []string{"- Team (internal, gets every build); testers: anna@example.com", "- Friends (external); testers: -", "Anna Example <anna@example.com> [\"ADMIN\"]"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
}
