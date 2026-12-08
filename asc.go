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
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// ascClient talks to the App Store Connect API with a team API key.
type ascClient struct {
	base   string // https://api.appstoreconnect.apple.com
	keyID  string
	issuer string
	key    *ecdsa.PrivateKey
	http   *http.Client

	mu      sync.Mutex
	token   string
	expires time.Time
}

func newASCClient(c *AppStoreConnect) (*ascClient, error) {
	pemBytes, err := os.ReadFile(c.KeyPath)
	if err != nil {
		return nil, fmt.Errorf("app_store_connect.key_path: %w", err)
	}
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		return nil, fmt.Errorf("app_store_connect.key_path: not a PEM file")
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("app_store_connect.key_path: %w", err)
	}
	ec, ok := k.(*ecdsa.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("app_store_connect.key_path: not an EC key")
	}
	return &ascClient{base: c.BaseURL, keyID: c.KeyID, issuer: c.IssuerID, key: ec, http: &http.Client{Timeout: 2 * time.Minute}}, nil
}

// jwt returns a token for the API, valid 15 minutes (Apple allows 20),
// reused until a minute before it expires.
func (c *ascClient) jwt() (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	if c.token != "" && now.Before(c.expires.Add(-time.Minute)) {
		return c.token, nil
	}
	enc := base64.RawURLEncoding
	header, _ := json.Marshal(map[string]string{"alg": "ES256", "kid": c.keyID, "typ": "JWT"})
	exp := now.Add(15 * time.Minute)
	claims, _ := json.Marshal(map[string]any{"iss": c.issuer, "iat": now.Unix(), "exp": exp.Unix(), "aud": "appstoreconnect-v1"})
	signing := enc.EncodeToString(header) + "." + enc.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signing))
	r, s, err := ecdsa.Sign(rand.Reader, c.key, sum[:])
	if err != nil {
		return "", err
	}
	// JWS wants r and s as two 32-byte big-endian numbers, not ASN.1.
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	c.token = signing + "." + enc.EncodeToString(sig)
	c.expires = exp
	return c.token, nil
}

// resource is a JSON:API resource object.
type resource struct {
	Type          string                     `json:"type"`
	ID            string                     `json:"id,omitempty"`
	Attributes    map[string]any             `json:"attributes,omitempty"`
	Relationships map[string]json.RawMessage `json:"relationships,omitempty"`
}

func (r resource) str(name string) string {
	if v, ok := r.Attributes[name].(string); ok {
		return v
	}
	return ""
}

type ref struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

func rel(typ, id string) json.RawMessage {
	b, _ := json.Marshal(map[string]ref{"data": {typ, id}})
	return b
}

// do sends a request; body is marshalled as JSON, and the answer's data is
// decoded into out (a resource or a slice of them) when out is not nil.
func (c *ascClient) do(ctx context.Context, method, path string, query url.Values, body, out any) error {
	tok, err := c.jwt()
	if err != nil {
		return err
	}
	u := c.base + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		return ascError(method, path, resp.StatusCode, data)
	}
	if out == nil || len(data) == 0 {
		return nil
	}
	var env struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(data, &env); err != nil {
		return fmt.Errorf("%s %s: %w", method, path, err)
	}
	return json.Unmarshal(env.Data, out)
}

// ascError turns the API's error list into one message, without the key
// or token.
func ascError(method, path string, status int, data []byte) error {
	var e struct {
		Errors []struct {
			Code   string `json:"code"`
			Title  string `json:"title"`
			Detail string `json:"detail"`
		} `json:"errors"`
	}
	var parts []string
	if json.Unmarshal(data, &e) == nil {
		for _, x := range e.Errors {
			parts = append(parts, strings.TrimSpace(x.Code+": "+x.Detail))
		}
	}
	if len(parts) == 0 {
		parts = append(parts, strings.TrimSpace(tail(string(data), 5)))
	}
	return &ascHTTPError{Status: status, msg: fmt.Sprintf("App Store Connect %s %s: HTTP %d: %s", method, path, status, strings.Join(parts, "; "))}
}

// ascHTTPError is an answer of the API other than success.
type ascHTTPError struct {
	Status int
	msg    string
}

func (e *ascHTTPError) Error() string { return e.msg }

func (c *ascClient) list(ctx context.Context, path string, q url.Values) ([]resource, error) {
	var out []resource
	err := c.do(ctx, http.MethodGet, path, q, nil, &out)
	return out, err
}

func (c *ascClient) create(ctx context.Context, r resource) (resource, error) {
	var out resource
	err := c.do(ctx, http.MethodPost, "/v1/"+r.Type, nil, map[string]resource{"data": r}, &out)
	return out, err
}

func (c *ascClient) update(ctx context.Context, r resource) error {
	return c.do(ctx, http.MethodPatch, "/v1/"+r.Type+"/"+r.ID, nil, map[string]resource{"data": r}, nil)
}

// MARK: Lookups

// app finds the app record by bundle ID. Apple's API cannot create one: it
// is made once in App Store Connect (Apps, +).
func (c *ascClient) app(ctx context.Context, bundleID string) (resource, error) {
	apps, err := c.list(ctx, "/v1/apps", url.Values{"filter[bundleId]": {bundleID}})
	if err != nil {
		return resource{}, err
	}
	for _, a := range apps {
		if a.str("bundleId") == bundleID {
			return a, nil
		}
	}
	return resource{}, fmt.Errorf("no app with bundle ID %s in App Store Connect; create its record once in App Store Connect (Apps, +)", bundleID)
}

// builds lists the app's newest builds, newest first.
func (c *ascClient) builds(ctx context.Context, appID string, limit int) ([]resource, error) {
	return c.list(ctx, "/v1/builds", url.Values{
		"filter[app]": {appID},
		"sort":        {"-uploadedDate"},
		"limit":       {fmt.Sprint(limit)},
	})
}

// build finds a build by its number (CFBundleVersion); empty: the newest
// one that finished processing.
func (c *ascClient) build(ctx context.Context, appID, number string) (resource, error) {
	q := url.Values{"filter[app]": {appID}, "sort": {"-uploadedDate"}, "limit": {"20"}}
	if number != "" {
		q.Set("filter[version]", number)
	} else {
		q.Set("filter[processingState]", "VALID")
	}
	bs, err := c.list(ctx, "/v1/builds", q)
	if err != nil {
		return resource{}, err
	}
	if len(bs) == 0 {
		if number != "" {
			return resource{}, fmt.Errorf("no build %s for this app", number)
		}
		return resource{}, fmt.Errorf("no processed build for this app yet")
	}
	return bs[0], nil
}

// editableVersion returns the App Store version with this version string,
// creating it when the app has none; Apple allows one version in
// preparation at a time.
func (c *ascClient) editableVersion(ctx context.Context, appID, versionString string) (resource, bool, error) {
	vs, err := c.list(ctx, "/v1/apps/"+appID+"/appStoreVersions", url.Values{"filter[platform]": {"IOS"}, "limit": {"10"}})
	if err != nil {
		return resource{}, false, err
	}
	for _, v := range vs {
		if v.str("versionString") == versionString {
			return v, false, nil
		}
	}
	v, err := c.create(ctx, resource{
		Type:          "appStoreVersions",
		Attributes:    map[string]any{"platform": "IOS", "versionString": versionString},
		Relationships: map[string]json.RawMessage{"app": rel("apps", appID)},
	})
	return v, true, err
}

// localization returns the version's localization for locale, creating it
// when missing.
func (c *ascClient) localization(ctx context.Context, versionID, locale string) (resource, error) {
	ls, err := c.list(ctx, "/v1/appStoreVersions/"+versionID+"/appStoreVersionLocalizations", url.Values{"limit": {"50"}})
	if err != nil {
		return resource{}, err
	}
	for _, l := range ls {
		if l.str("locale") == locale {
			return l, nil
		}
	}
	return c.create(ctx, resource{
		Type:          "appStoreVersionLocalizations",
		Attributes:    map[string]any{"locale": locale},
		Relationships: map[string]json.RawMessage{"appStoreVersion": rel("appStoreVersions", versionID)},
	})
}

// screenshotSet returns the localization's set for a display type, such as
// APP_IPHONE_67, creating it when missing.
func (c *ascClient) screenshotSet(ctx context.Context, localizationID, displayType string) (resource, error) {
	sets, err := c.list(ctx, "/v1/appStoreVersionLocalizations/"+localizationID+"/appScreenshotSets", url.Values{"limit": {"50"}})
	if err != nil {
		return resource{}, err
	}
	for _, s := range sets {
		if s.str("screenshotDisplayType") == displayType {
			return s, nil
		}
	}
	return c.create(ctx, resource{
		Type:          "appScreenshotSets",
		Attributes:    map[string]any{"screenshotDisplayType": displayType},
		Relationships: map[string]json.RawMessage{"appStoreVersionLocalization": rel("appStoreVersionLocalizations", localizationID)},
	})
}

// uploadScreenshot reserves a screenshot in the set, sends the file's parts
// where Apple says, and commits it with the file's MD5.
func (c *ascClient) uploadScreenshot(ctx context.Context, setID, name string, data []byte, md5hex string) (resource, error) {
	shot, err := c.create(ctx, resource{
		Type:          "appScreenshots",
		Attributes:    map[string]any{"fileName": name, "fileSize": len(data)},
		Relationships: map[string]json.RawMessage{"appScreenshotSet": rel("appScreenshotSets", setID)},
	})
	if err != nil {
		return resource{}, err
	}
	if err := c.sendParts(ctx, "screenshot "+name, shot.Attributes["uploadOperations"], data); err != nil {
		return resource{}, err
	}
	err = c.update(ctx, resource{Type: "appScreenshots", ID: shot.ID, Attributes: map[string]any{"uploaded": true, "sourceFileChecksum": md5hex}})
	return shot, err
}

// createBetaGroup makes a TestFlight group for the app and puts the testers
// in it: existing ones by email, new ones created. Internal groups take only
// App Store Connect users, and get every build: Apple's API cannot give
// an internal group a single build.
func (c *ascClient) createBetaGroup(ctx context.Context, appID, name string, internal bool, testers []string) (resource, error) {
	attrs := map[string]any{"name": name}
	if internal {
		attrs["isInternalGroup"] = true
		attrs["hasAccessToAllBuilds"] = true
	}
	g, err := c.create(ctx, resource{Type: "betaGroups", Attributes: attrs, Relationships: map[string]json.RawMessage{"app": rel("apps", appID)}})
	if err != nil {
		return resource{}, err
	}
	g.Attributes = map[string]any{"name": name, "isInternalGroup": internal, "hasAccessToAllBuilds": internal}
	groups, _ := json.Marshal(map[string][]ref{"data": {{"betaGroups", g.ID}}})
	for _, email := range testers {
		have, err := c.list(ctx, "/v1/betaTesters", url.Values{"filter[email]": {email}, "limit": {"5"}})
		if err != nil {
			return g, err
		}
		if len(have) > 0 {
			err = c.do(ctx, http.MethodPost, "/v1/betaGroups/"+g.ID+"/relationships/betaTesters", nil, map[string][]ref{"data": {{"betaTesters", have[0].ID}}}, nil)
		} else {
			_, err = c.create(ctx, resource{Type: "betaTesters", Attributes: map[string]any{"email": email}, Relationships: map[string]json.RawMessage{"betaGroups": groups}})
		}
		if err != nil {
			return g, fmt.Errorf("group %s made, but tester %s: %w", name, email, err)
		}
	}
	return g, nil
}
