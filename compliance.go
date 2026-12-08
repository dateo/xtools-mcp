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
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Export compliance is a legal statement of the app's owner. The tool
// records the answers it is given and never assumes one.

type complianceIn struct {
	Project                 string `json:"project" jsonschema:"the project name"`
	Build                   string `json:"build" jsonschema:"the build number (CFBundleVersion)"`
	NonExemptEncryption     bool   `json:"non_exempt_encryption" jsonschema:"the owner's answer: the app uses encryption that is not exempt (beyond what Apple's OS does for it)"`
	ThirdPartyCryptography  bool   `json:"third_party_cryptography,omitempty" jsonschema:"the owner's answer: standard algorithms instead of, or in addition to, Apple's OS (non_exempt_encryption only)"`
	ProprietaryCryptography bool   `json:"proprietary_cryptography,omitempty" jsonschema:"the owner's answer: proprietary algorithms not accepted as standard (non_exempt_encryption only)"`
	FrenchStore             bool   `json:"french_store,omitempty" jsonschema:"the owner's answer: the app is available on the App Store in France (non_exempt_encryption only)"`
	Description             string `json:"description,omitempty" jsonschema:"what the encryption is for, for a new declaration, e.g. VPN tunnel (WireGuard)"`
}

// closedDeclaration states cannot be given to new builds.
var closedDeclaration = map[string]bool{"REJECTED": true, "INVALID": true, "EXPIRED": true}

func (s *Server) exportCompliance(ctx context.Context, req *mcp.CallToolRequest, in complianceIn) (*mcp.CallToolResult, any, error) {
	if !buildPattern.MatchString(in.Build) {
		return nil, nil, fmt.Errorf("build %q: give the build number", in.Build)
	}
	if !in.NonExemptEncryption && (in.ThirdPartyCryptography || in.ProprietaryCryptography || in.FrenchStore) {
		return nil, nil, fmt.Errorf("the algorithm and France answers only apply with non_exempt_encryption")
	}
	if in.NonExemptEncryption && !in.ThirdPartyCryptography && !in.ProprietaryCryptography {
		return nil, nil, fmt.Errorf("non-exempt encryption needs standard (third_party_cryptography) or proprietary algorithms, or both")
	}
	if in.FrenchStore {
		return nil, nil, fmt.Errorf("the French store needs Apple's export documents (the ANSSI declaration), which this tool does not upload; answer in App Store Connect")
	}
	c, app, err := s.ascApp(ctx, in.Project)
	if err != nil {
		return nil, nil, err
	}
	build, err := c.build(ctx, app.ID, in.Build)
	if err != nil {
		return nil, nil, err
	}
	var b strings.Builder
	patch := resource{Type: "builds", ID: build.ID, Attributes: map[string]any{"usesNonExemptEncryption": in.NonExemptEncryption}}
	// Apple takes a declaration only where documents are due: proprietary
	// algorithms, or standard ones on the French store (refused above).
	// Standard algorithms elsewhere need none; the build's answer is all.
	if in.NonExemptEncryption && in.ProprietaryCryptography {
		decl, made, err := c.encryptionDeclaration(ctx, app.ID, in)
		if err != nil {
			return nil, nil, err
		}
		if made {
			fmt.Fprintf(&b, "Made the encryption declaration %s.\n", decl.ID)
		}
		fmt.Fprintf(&b, "Declaration %s (%s): third-party algorithms %v, proprietary %v, French store no.\n", decl.ID, decl.str("appEncryptionDeclarationState"), in.ThirdPartyCryptography, in.ProprietaryCryptography)
		patch.Relationships = map[string]json.RawMessage{"appEncryptionDeclaration": rel("appEncryptionDeclarations", decl.ID)}
	} else if in.NonExemptEncryption {
		b.WriteString("Standard algorithms outside France: Apple needs no declaration or documents.\n")
	}
	if err := c.update(ctx, patch); err != nil {
		return nil, nil, err
	}
	// Apple answers the PATCH with success even where it keeps nothing, as
	// for "true" on standard algorithms outside France without a
	// declaration (its web UI records those answers as false).
	var after resource
	if err := c.do(ctx, http.MethodGet, "/v1/builds/"+build.ID, nil, nil, &after); err != nil {
		return nil, nil, err
	}
	if v, ok := after.Attributes["usesNonExemptEncryption"].(bool); !ok || v != in.NonExemptEncryption {
		return nil, nil, fmt.Errorf("App Store Connect did not keep the answer for build %s (it reads %v). For standard algorithms outside France, its web UI records non-exempt encryption as false; ask the person again", in.Build, after.Attributes["usesNonExemptEncryption"])
	}
	fmt.Fprintf(&b, "Build %s: uses non-exempt encryption %v.\n", in.Build, in.NonExemptEncryption)
	var detail resource
	if err := c.do(ctx, http.MethodGet, "/v1/builds/"+build.ID+"/buildBetaDetail", nil, nil, &detail); err == nil {
		fmt.Fprintf(&b, "TestFlight: internal %s, external %s.\n", detail.str("internalBuildState"), detail.str("externalBuildState"))
	}
	return text(b.String()), nil, nil
}

// encryptionDeclaration returns the app's open declaration with these
// answers, or makes one.
func (c *ascClient) encryptionDeclaration(ctx context.Context, appID string, in complianceIn) (resource, bool, error) {
	// The live API has no /v1/apps/{id}/appEncryptionDeclarations, which
	// the OpenAPI spec lists; the filtered list works.
	ds, err := c.list(ctx, "/v1/appEncryptionDeclarations", url.Values{"filter[app]": {appID}, "limit": {"50"}})
	if err != nil {
		return resource{}, false, err
	}
	for _, d := range ds {
		third, _ := d.Attributes["containsThirdPartyCryptography"].(bool)
		prop, _ := d.Attributes["containsProprietaryCryptography"].(bool)
		french, _ := d.Attributes["availableOnFrenchStore"].(bool)
		if third == in.ThirdPartyCryptography && prop == in.ProprietaryCryptography && !french && !closedDeclaration[d.str("appEncryptionDeclarationState")] {
			return d, false, nil
		}
	}
	if strings.TrimSpace(in.Description) == "" {
		return resource{}, false, fmt.Errorf("the app has no declaration with these answers yet: give a description of what the encryption is for")
	}
	d, err := c.create(ctx, resource{
		Type: "appEncryptionDeclarations",
		Attributes: map[string]any{
			"appDescription":                  in.Description,
			"containsThirdPartyCryptography":  in.ThirdPartyCryptography,
			"containsProprietaryCryptography": in.ProprietaryCryptography,
			"availableOnFrenchStore":          false,
		},
		Relationships: map[string]json.RawMessage{"app": rel("apps", appID)},
	})
	return d, err == nil, err
}
