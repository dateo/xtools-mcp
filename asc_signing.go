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
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Distribution signing through the API: an Apple Distribution certificate
// whose key stays in the state folder, and an App Store profile per bundle.

// identity is the distribution certificate and its key, as PEM files for
// rcodesign.
type identity struct {
	CertID   string
	Team     string
	Expires  time.Time
	KeyFile  string
	CertFile string
	Created  bool
}

// distributionIdentity returns the certificate kept in dir, or makes one:
// a new RSA key and a CSR that Apple signs. It never revokes a certificate;
// when the team has no room for another, the error lists the ones it has.
func (c *ascClient) distributionIdentity(ctx context.Context, dir string) (identity, error) {
	id := identity{KeyFile: filepath.Join(dir, "distribution.key.pem"), CertFile: filepath.Join(dir, "distribution.cert.pem")}
	if certID, err := os.ReadFile(filepath.Join(dir, "distribution.id")); err == nil {
		id.CertID = strings.TrimSpace(string(certID))
		var cert resource
		err := c.do(ctx, http.MethodGet, "/v1/certificates/"+id.CertID, nil, nil, &cert)
		if err == nil && fileExists(id.KeyFile) && fileExists(id.CertFile) {
			if err := id.read(); err == nil && time.Until(id.Expires) > 24*time.Hour {
				return id, nil
			}
		}
		var apiErr *ascHTTPError
		if err != nil && !(errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound) {
			return identity{}, err
		}
	}

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return identity{}, err
	}
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: "xtools-mcp"}}, key)
	if err != nil {
		return identity{}, err
	}
	csrPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csr})
	cert, err := c.create(ctx, resource{Type: "certificates", Attributes: map[string]any{"certificateType": "DISTRIBUTION", "csrContent": string(csrPEM)}})
	if err != nil {
		have, _ := c.list(ctx, "/v1/certificates", url.Values{"filter[certificateType]": {"DISTRIBUTION,IOS_DISTRIBUTION"}, "limit": {"50"}})
		var names []string
		for _, h := range have {
			names = append(names, fmt.Sprintf("%s (%s, until %s)", h.str("displayName"), h.str("certificateType"), h.str("expirationDate")))
		}
		return identity{}, fmt.Errorf("creating a distribution certificate: %w; the team has: %s. Revoking one is up to a person in the developer account", err, strings.Join(names, "; "))
	}
	der, err := base64.StdEncoding.DecodeString(cert.str("certificateContent"))
	if err != nil {
		return identity{}, fmt.Errorf("certificate %s: %w", cert.ID, err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return identity{}, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return identity{}, err
	}
	for _, f := range []struct {
		path string
		data []byte
	}{
		{id.KeyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})},
		{id.CertFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})},
		{filepath.Join(dir, "distribution.id"), []byte(cert.ID + "\n")},
	} {
		if err := os.WriteFile(f.path, f.data, 0o600); err != nil {
			return identity{}, err
		}
	}
	id.CertID, id.Created = cert.ID, true
	return id, id.read()
}

// read takes the team and the expiry from the certificate file.
func (id *identity) read() error {
	data, err := os.ReadFile(id.CertFile)
	if err != nil {
		return err
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return fmt.Errorf("%s: not PEM", id.CertFile)
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return err
	}
	if len(cert.Subject.OrganizationalUnit) == 0 {
		return fmt.Errorf("the distribution certificate names no team")
	}
	id.Team, id.Expires = cert.Subject.OrganizationalUnit[0], cert.NotAfter
	return nil
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// profileName marks the profiles this tool makes, so it only ever replaces
// its own.
func profileName(bundleID string) string { return "xtools-mcp " + bundleID }

// appStoreProfile returns an active App Store profile for the bundle ID
// with the certificate, making it when there is none; an outdated one of
// this tool's (another certificate, or invalid after a capability changed)
// is deleted first.
func (c *ascClient) appStoreProfile(ctx context.Context, bundleID, certID string) ([]byte, error) {
	ids, err := c.list(ctx, "/v1/bundleIds", url.Values{"filter[identifier]": {bundleID}, "filter[platform]": {"IOS"}, "limit": {"50"}})
	if err != nil {
		return nil, err
	}
	bundleRes := ""
	for _, b := range ids {
		if b.str("identifier") == bundleID {
			bundleRes = b.ID
		}
	}
	if bundleRes == "" {
		return nil, fmt.Errorf("no identifier %s in the developer account; register it (Certificates, Identifiers & Profiles)", bundleID)
	}
	name := profileName(bundleID)
	ps, err := c.list(ctx, "/v1/profiles", url.Values{"filter[name]": {name}, "filter[profileType]": {"IOS_APP_STORE"}, "limit": {"50"}})
	if err != nil {
		return nil, err
	}
	for _, p := range ps {
		if p.str("name") != name {
			continue
		}
		if p.str("profileState") == "ACTIVE" {
			var certs []ref
			if err := c.do(ctx, http.MethodGet, "/v1/profiles/"+p.ID+"/relationships/certificates", nil, nil, &certs); err != nil {
				return nil, err
			}
			for _, cr := range certs {
				if cr.ID == certID {
					return base64.StdEncoding.DecodeString(p.str("profileContent"))
				}
			}
		}
		if err := c.do(ctx, http.MethodDelete, "/v1/profiles/"+p.ID, nil, nil, nil); err != nil {
			return nil, err
		}
	}
	certs, _ := json.Marshal(map[string][]ref{"data": {{"certificates", certID}}})
	p, err := c.create(ctx, resource{
		Type:       "profiles",
		Attributes: map[string]any{"name": name, "profileType": "IOS_APP_STORE"},
		Relationships: map[string]json.RawMessage{
			"bundleId":     rel("bundleIds", bundleRes),
			"certificates": certs,
		},
	})
	if err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(p.str("profileContent"))
}

// MARK: Uploads

type uploadOp struct {
	Method         string `json:"method"`
	URL            string `json:"url"`
	Length         int    `json:"length"`
	Offset         int    `json:"offset"`
	RequestHeaders []struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	} `json:"requestHeaders"`
}

// sendParts sends a reserved file's parts to the presigned URLs Apple gave
// in its uploadOperations.
func (c *ascClient) sendParts(ctx context.Context, what string, operations any, data []byte) error {
	raw, _ := json.Marshal(operations)
	var ops []uploadOp
	if err := json.Unmarshal(raw, &ops); err != nil || len(ops) == 0 {
		return fmt.Errorf("%s: no upload operations in the reservation", what)
	}
	for _, op := range ops {
		if op.Offset < 0 || op.Length < 0 || op.Offset+op.Length > len(data) {
			return fmt.Errorf("%s: upload part out of range", what)
		}
		req, err := http.NewRequestWithContext(ctx, op.Method, op.URL, bytes.NewReader(data[op.Offset:op.Offset+op.Length]))
		if err != nil {
			return err
		}
		for _, h := range op.RequestHeaders {
			req.Header.Set(h.Name, h.Value)
		}
		resp, err := c.http.Do(req) // a presigned URL: no API token
		if err != nil {
			return fmt.Errorf("%s: upload: %w", what, err)
		}
		resp.Body.Close()
		if resp.StatusCode >= 300 {
			return fmt.Errorf("%s: upload part at %d: HTTP %d", what, op.Offset, resp.StatusCode)
		}
	}
	return nil
}

// uploadBuild sends an .ipa with the Build Uploads API and returns the
// upload, which Apple then processes into a build.
func (c *ascClient) uploadBuild(ctx context.Context, appID, version, number, name string, ipa []byte, md5hex string) (resource, error) {
	up, err := c.create(ctx, resource{
		Type:          "buildUploads",
		Attributes:    map[string]any{"cfBundleShortVersionString": version, "cfBundleVersion": number, "platform": "IOS"},
		Relationships: map[string]json.RawMessage{"app": rel("apps", appID)},
	})
	if err != nil {
		return resource{}, err
	}
	file, err := c.create(ctx, resource{
		Type:          "buildUploadFiles",
		Attributes:    map[string]any{"fileName": name, "fileSize": len(ipa), "uti": "com.apple.ipa", "assetType": "ASSET"},
		Relationships: map[string]json.RawMessage{"buildUpload": rel("buildUploads", up.ID)},
	})
	if err != nil {
		return up, err
	}
	if err := c.sendParts(ctx, name, file.Attributes["uploadOperations"], ipa); err != nil {
		return up, err
	}
	err = c.update(ctx, resource{Type: "buildUploadFiles", ID: file.ID, Attributes: map[string]any{
		"uploaded":            true,
		"sourceFileChecksums": map[string]any{"file": map[string]any{"hash": md5hex, "algorithm": "MD5"}},
	}})
	return up, err
}

// buildUploadState waits until Apple has taken the upload (COMPLETE) or
// turned it down (FAILED), or the wait is over, and returns the last state
// with its errors, warnings and notes.
func (c *ascClient) buildUploadState(ctx context.Context, id string, wait, every time.Duration) (string, []string, error) {
	deadline := time.Now().Add(wait)
	for {
		var up resource
		if err := c.do(ctx, http.MethodGet, "/v1/buildUploads/"+id, nil, nil, &up); err != nil {
			return "", nil, err
		}
		raw, _ := json.Marshal(up.Attributes["state"])
		var st struct {
			State                   string `json:"state"`
			Errors, Warnings, Infos []struct {
				Code        string `json:"code"`
				Description string `json:"description"`
			}
		}
		_ = json.Unmarshal(raw, &st)
		var notes []string
		for _, l := range []struct {
			kind string
			list []struct {
				Code        string `json:"code"`
				Description string `json:"description"`
			}
		}{{"error", st.Errors}, {"warning", st.Warnings}, {"note", st.Infos}} {
			for _, d := range l.list {
				notes = append(notes, fmt.Sprintf("%s %s: %s", l.kind, d.Code, d.Description))
			}
		}
		if st.State == "COMPLETE" || st.State == "FAILED" || time.Now().After(deadline) {
			return st.State, notes, nil
		}
		select {
		case <-ctx.Done():
			return st.State, notes, ctx.Err()
		case <-time.After(every):
		}
	}
}
