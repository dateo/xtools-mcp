package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"image"
	"image/color"
	"image/png"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dateo/xtools-mcp/internal/assetcar"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"howett.net/plist"
)

func writePlist(t *testing.T, path string, v any, format int) {
	t.Helper()
	data, err := plist.Marshal(v, format)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

const xcodeEntitlements = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>aps-environment</key>
	<string>development</string>
	<key>com.apple.developer.networking.networkextension</key>
	<array><string>packet-tunnel-provider</string></array>
	<key>keychain-access-groups</key>
	<array><string>$(AppIdentifierPrefix)$(APP_ID).shared</string></array>
</dict>
</plist>`

func storeProfile(appID string) map[string]any {
	return map[string]any{"Entitlements": map[string]any{
		"application-identifier":                          "TEAM1." + appID,
		"keychain-access-groups":                          []any{"TEAM1.*", "com.apple.token"},
		"aps-environment":                                 "production",
		"com.apple.developer.networking.networkextension": []any{"packet-tunnel-provider", "app-proxy-provider"},
		"beta-reports-active":                             true,
		"get-task-allow":                                  false,
	}}
}

func TestEntitlementsForDistribution(t *testing.T) {
	out, err := entitlementsFor([]byte(xcodeEntitlements), "com.example.app", "TEAM1", map[string]string{"APP_ID": "com.example.app"}, storeProfile("com.example.app"))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if _, err := plist.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"aps-environment":                                 "production",
		"keychain-access-groups":                          []any{"TEAM1.com.example.app.shared"},
		"application-identifier":                          "TEAM1.com.example.app",
		"com.apple.developer.team-identifier":             "TEAM1",
		"get-task-allow":                                  false,
		"beta-reports-active":                             true,
		"com.apple.developer.networking.networkextension": []any{"packet-tunnel-provider"},
	}
	gj, _ := json.Marshal(got)
	wj, _ := json.Marshal(want)
	if string(gj) != string(wj) {
		t.Errorf("entitlements:\n got %s\nwant %s", gj, wj)
	}

	// What the profile does not grant, and settings nobody gave, are errors.
	noNE := storeProfile("com.example.app")
	delete(noNE["Entitlements"].(map[string]any), "com.apple.developer.networking.networkextension")
	if _, err := entitlementsFor([]byte(xcodeEntitlements), "com.example.app", "TEAM1", map[string]string{"APP_ID": "x"}, noNE); err == nil || !strings.Contains(err.Error(), "networkextension") {
		t.Errorf("missing capability: %v", err)
	}
	if _, err := entitlementsFor([]byte(xcodeEntitlements), "com.example.app", "TEAM1", nil, storeProfile("com.example.app")); err == nil || !strings.Contains(err.Error(), "APP_ID") {
		t.Errorf("unknown setting: %v", err)
	}
	if _, err := entitlementsFor([]byte(xcodeEntitlements), "com.example.app", "TEAM2", map[string]string{"APP_ID": "x"}, storeProfile("com.example.app")); err == nil {
		t.Error("a group of another team was accepted")
	}
}

func TestAddIconWritesCatalogAndKeys(t *testing.T) {
	dir := t.TempDir()
	img := image.NewNRGBA(image.Rect(0, 0, 1024, 1024))
	for i := range img.Pix {
		img.Pix[i] = []byte{0x20, 0x80, 0xc0, 0xff}[i%4]
	}
	var buf bytes.Buffer
	png.Encode(&buf, img)
	os.WriteFile(filepath.Join(dir, "AppIcon.png"), buf.Bytes(), 0o644)
	writePlist(t, filepath.Join(dir, "Info.plist"), map[string]any{
		"CFBundleIdentifier": "com.example.app", "CFBundleIconFile": "AppIcon",
		"UIDeviceFamily": []any{1, 2}, "MinimumOSVersion": "17.0",
	}, plist.BinaryFormat)
	bs, err := appBundles(dir)
	if err != nil {
		t.Fatal(err)
	}
	icon, err := addIcon(bs[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := bs[0].save(); err != nil {
		t.Fatal(err)
	}
	if _, err := compileCatalogs(dir, icon); err != nil {
		t.Fatal(err)
	}
	car, _ := os.ReadFile(filepath.Join(dir, "Assets.car"))
	if want, _ := assetcar.Write(*icon); !bytes.Equal(car, want) {
		t.Errorf("Assets.car is not the icon catalog")
	}
	if _, err := compileCatalogs(dir, icon); err == nil || !strings.Contains(err.Error(), "already has an Assets.car") {
		t.Errorf("a second icon catalog: %v", err)
	}
	for name, px := range map[string]int{"AppIcon60x60@2x.png": 120, "AppIcon76x76@2x~ipad.png": 152} {
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		im, err := png.Decode(f)
		f.Close()
		if err != nil || im.Bounds().Dx() != px || im.Bounds().Dy() != px {
			t.Fatalf("%s: %v %v", name, err, im.Bounds())
		}
		if c := color.NRGBAModel.Convert(im.At(px/2, px/3)).(color.NRGBA); c != (color.NRGBA{0x20, 0x80, 0xc0, 0xff}) {
			t.Errorf("%s: scaled color %v", name, c)
		}
	}
	if fileExists(filepath.Join(dir, "AppIcon.png")) {
		t.Error("xtool's loose icon is still there")
	}
	info, format, _ := readPlist(filepath.Join(dir, "Info.plist"))
	if format != plist.BinaryFormat {
		t.Errorf("format %d", format)
	}
	if _, ok := info["CFBundleIconFile"]; ok {
		t.Error("CFBundleIconFile left")
	}
	primary := info["CFBundleIcons~ipad"].(map[string]any)["CFBundlePrimaryIcon"].(map[string]any)
	if primary["CFBundleIconName"] != "AppIcon" || len(primary["CFBundleIconFiles"].([]any)) != 2 {
		t.Errorf("CFBundleIcons~ipad: %v", primary)
	}
	if info["CFBundleIcons"] == nil {
		t.Error("no CFBundleIcons")
	}
}

func TestXcodeOfReadsTheSDKsXcode(t *testing.T) {
	contents := filepath.Join(t.TempDir(), "Xcode.app", "Contents")
	sdk := filepath.Join(contents, "Developer", "Platforms", "iPhoneOS.platform", "Developer", "SDKs", "iPhoneOS.sdk")
	os.MkdirAll(sdk, 0o755)
	writePlist(t, filepath.Join(contents, "Info.plist"), map[string]any{"DTXcode": "2720"}, plist.XMLFormat)
	writePlist(t, filepath.Join(contents, "version.plist"), map[string]any{"ProductBuildVersion": "18C52"}, plist.XMLFormat)
	v, err := xcodeOf(sdk)
	if err != nil || v != (xcodeVersion{"2720", "18C52"}) {
		t.Fatalf("%v %v", v, err)
	}
}

func TestZipIPAKeepsPayloadAndModes(t *testing.T) {
	work := t.TempDir()
	app := filepath.Join(work, "Payload", "A.app")
	os.MkdirAll(filepath.Join(app, "PlugIns", "E.appex"), 0o755)
	os.WriteFile(filepath.Join(app, "A"), []byte("bin"), 0o755)
	os.WriteFile(filepath.Join(app, "PlugIns", "E.appex", "Info.plist"), []byte("x"), 0o644)
	out := filepath.Join(work, "A.ipa")
	if err := zipIPA(filepath.Join(work, "Payload"), out); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.OpenReader(out)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	names := map[string]os.FileMode{}
	for _, f := range zr.File {
		names[f.Name] = f.Mode()
	}
	if m, ok := names["Payload/A.app/A"]; !ok || m.Perm() != 0o755 {
		t.Errorf("executable: %v %v; all: %v", ok, m, names)
	}
	if _, ok := names["Payload/A.app/PlugIns/E.appex/Info.plist"]; !ok {
		t.Errorf("names: %v", names)
	}
}

// signingAPI fakes the certificate, profile and build upload endpoints.
type signingAPI struct {
	t       *testing.T
	mu      sync.Mutex
	calls   []string
	ca      *x509.Certificate
	caKey   *ecdsa.PrivateKey
	blob    []byte
	patch   map[string]any
	polls   int
	profile []byte
}

func (f *signingAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	data := func(v any) { b, _ := json.Marshal(map[string]any{"data": v}); w.Write(b) }
	var in struct{ Data resource }
	if r.Method == http.MethodPost || r.Method == http.MethodPatch {
		json.NewDecoder(r.Body).Decode(&in)
	}
	switch p := r.Method + " " + r.URL.Path; {
	case p == "POST /v1/certificates":
		block, _ := pem.Decode([]byte(in.Data.str("csrContent")))
		csr, err := x509.ParseCertificateRequest(block.Bytes)
		if err != nil {
			f.t.Error(err)
		}
		tmpl := &x509.Certificate{SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: "Apple Distribution: Example", OrganizationalUnit: []string{"TEAM1"}},
			NotBefore: time.Now(), NotAfter: time.Now().AddDate(1, 0, 0)}
		der, _ := x509.CreateCertificate(rand.Reader, tmpl, f.ca, csr.PublicKey, f.caKey)
		w.WriteHeader(201)
		data(resource{Type: "certificates", ID: "cert1", Attributes: map[string]any{"certificateContent": base64.StdEncoding.EncodeToString(der)}})
	case p == "GET /v1/certificates/cert1":
		data(resource{Type: "certificates", ID: "cert1"})
	case p == "GET /v1/bundleIds":
		data([]resource{{Type: "bundleIds", ID: "bid1", Attributes: map[string]any{"identifier": r.URL.Query().Get("filter[identifier]")}}})
	case p == "GET /v1/profiles":
		data([]resource{{Type: "profiles", ID: "old", Attributes: map[string]any{"name": r.URL.Query().Get("filter[name]"), "profileState": "INVALID"}}})
	case p == "DELETE /v1/profiles/old":
		w.WriteHeader(204)
	case p == "POST /v1/profiles":
		var certs struct{ Data []ref }
		json.Unmarshal(in.Data.Relationships["certificates"], &certs)
		if len(certs.Data) != 1 || certs.Data[0].ID != "cert1" || in.Data.str("profileType") != "IOS_APP_STORE" {
			f.t.Errorf("profile request: %+v", in.Data)
		}
		w.WriteHeader(201)
		data(resource{Type: "profiles", ID: "new", Attributes: map[string]any{"profileContent": base64.StdEncoding.EncodeToString(f.profile)}})
	case p == "POST /v1/buildUploads":
		w.WriteHeader(201)
		data(resource{Type: "buildUploads", ID: "up1"})
	case p == "POST /v1/buildUploadFiles":
		size := int(in.Data.Attributes["fileSize"].(float64))
		w.WriteHeader(201)
		data(resource{Type: "buildUploadFiles", ID: "file1", Attributes: map[string]any{"uploadOperations": []map[string]any{
			{"method": "PUT", "url": "http://" + r.Host + "/blob", "offset": 0, "length": size},
		}}})
	case p == "PUT /blob":
		f.blob, _ = io.ReadAll(r.Body)
	case p == "PATCH /v1/buildUploadFiles/file1":
		f.patch = in.Data.Attributes
	case p == "GET /v1/buildUploads/up1":
		f.polls++
		state := "PROCESSING"
		if f.polls > 1 {
			state = "COMPLETE"
		}
		data(resource{Type: "buildUploads", ID: "up1", Attributes: map[string]any{"state": map[string]any{"state": state, "warnings": []any{map[string]any{"code": "W1", "description": "a warning"}}}}})
	default:
		f.t.Errorf("unexpected %s", p)
		w.WriteHeader(404)
	}
}

func (f *signingAPI) count(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func newSigningAPI(t *testing.T) (*ascClient, *signingAPI) {
	t.Helper()
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	caTmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Test CA"}, NotBefore: time.Now(), NotAfter: time.Now().AddDate(2, 0, 0), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	caDER, _ := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	ca, _ := x509.ParseCertificate(caDER)
	f := &signingAPI{t: t, ca: ca, caKey: caKey, profile: []byte("CMS<?xml version=\"1.0\"?><plist version=\"1.0\"><dict><key>TeamIdentifier</key><array><string>TEAM1</string></array></dict></plist>sig")}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	return &ascClient{base: srv.URL, keyID: "K", issuer: "I", key: key, http: srv.Client()}, f
}

func TestDistributionIdentityIsMadeOnceAndKept(t *testing.T) {
	c, f := newSigningAPI(t)
	dir := filepath.Join(t.TempDir(), "appstore")
	id, err := c.distributionIdentity(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if !id.Created || id.Team != "TEAM1" || id.CertID != "cert1" {
		t.Fatalf("identity: %+v", id)
	}
	if st, _ := os.Stat(id.KeyFile); st.Mode().Perm() != 0o600 {
		t.Errorf("key file mode %v", st.Mode())
	}
	again, err := c.distributionIdentity(context.Background(), dir)
	if err != nil || again.Created || again.CertID != "cert1" {
		t.Fatalf("second call: %+v %v", again, err)
	}
	if n := f.count("POST /v1/certificates"); n != 1 {
		t.Errorf("certificates made: %d", n)
	}
}

func TestAppStoreProfileReplacesOnlyItsOutdatedOne(t *testing.T) {
	c, f := newSigningAPI(t)
	der, err := c.appStoreProfile(context.Background(), "com.example.app", "cert1")
	if err != nil {
		t.Fatal(err)
	}
	info, err := profileInfo(der)
	if err != nil || info["TeamIdentifier"].([]any)[0] != "TEAM1" {
		t.Fatalf("profile: %v %v", info, err)
	}
	if f.count("DELETE /v1/profiles/old") != 1 || f.count("POST /v1/profiles") != 1 {
		t.Errorf("calls: %v", f.calls)
	}
}

func TestUploadBuildSendsTheIPAAndWaits(t *testing.T) {
	c, f := newSigningAPI(t)
	ipa := []byte("PK fake ipa")
	up, err := c.uploadBuild(context.Background(), "app1", "1.0", "202612081234", "A-202612081234.ipa", ipa, "abc123")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(f.blob, ipa) {
		t.Errorf("uploaded %q", f.blob)
	}
	sums, _ := json.Marshal(f.patch)
	if !strings.Contains(string(sums), `"uploaded":true`) || !strings.Contains(string(sums), `"hash":"abc123"`) {
		t.Errorf("commit: %s", sums)
	}
	state, notes, err := c.buildUploadState(context.Background(), up.ID, time.Minute, time.Millisecond)
	if err != nil || state != "COMPLETE" || len(notes) != 1 || !strings.Contains(notes[0], "W1") {
		t.Errorf("state %q notes %v err %v", state, notes, err)
	}
}

func TestExportComplianceReusesADeclarationAndLinksTheBuild(t *testing.T) {
	s, f, _ := newFakeASC(t)
	var mu sync.Mutex
	var patch map[string]any
	created := 0
	declState := "APPROVED"
	keepBare := false
	inner := f.srv.Config.Handler
	f.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/appEncryptionDeclarations":
			if r.URL.Query().Get("filter[app]") != "app1" {
				t.Errorf("filter: %v", r.URL.Query())
			}
			io.WriteString(w, `{"data":[{"type":"appEncryptionDeclarations","id":"d-old","attributes":{"containsThirdPartyCryptography":false,"containsProprietaryCryptography":true,"availableOnFrenchStore":false,"appEncryptionDeclarationState":"`+declState+`"}}]}`)
		case "POST /v1/appEncryptionDeclarations":
			created++
			w.WriteHeader(201)
			io.WriteString(w, `{"data":{"type":"appEncryptionDeclarations","id":"d-new","attributes":{"appEncryptionDeclarationState":"CREATED"}}}`)
		case "PATCH /v1/builds/b2":
			var in struct{ Data map[string]any }
			json.NewDecoder(r.Body).Decode(&in)
			patch = in.Data
		case "GET /v1/builds/b2":
			// Like Apple: true sticks only with a declaration.
			attrs, _ := patch["attributes"].(map[string]any)
			v := attrs["usesNonExemptEncryption"]
			if v == true && patch["relationships"] == nil && !keepBare {
				v = nil
			}
			b, _ := json.Marshal(map[string]any{"data": map[string]any{"type": "builds", "id": "b2", "attributes": map[string]any{"usesNonExemptEncryption": v}}})
			w.Write(b)
		case "GET /v1/builds/b2/buildBetaDetail":
			io.WriteString(w, `{"data":{"type":"buildBetaDetails","id":"x","attributes":{"internalBuildState":"READY_FOR_BETA_TESTING","externalBuildState":"READY_FOR_BETA_SUBMISSION"}}}`)
		default:
			inner.ServeHTTP(w, r)
		}
	})
	// Standard algorithms outside France: no declaration, only the build.
	std := complianceIn{Project: "app", Build: "202612081200", NonExemptEncryption: true, ThirdPartyCryptography: true}
	if _, _, err := s.exportCompliance(context.Background(), nil, std); err == nil || !strings.Contains(err.Error(), "did not keep") {
		t.Errorf("an answer Apple dropped was reported as kept: %v", err)
	}
	keepBare = true
	if _, _, err := s.exportCompliance(context.Background(), nil, std); err != nil {
		t.Fatal(err)
	}
	if pj, _ := json.Marshal(patch); !strings.Contains(string(pj), `"usesNonExemptEncryption":true`) || strings.Contains(string(pj), "appEncryptionDeclaration") || created != 0 {
		t.Errorf("standard algorithms: patch %s, created %d", pj, created)
	}

	in := complianceIn{Project: "app", Build: "202612081200", NonExemptEncryption: true, ProprietaryCryptography: true}
	res, _, err := s.exportCompliance(context.Background(), nil, in)
	if err != nil {
		t.Fatal(err)
	}
	pj, _ := json.Marshal(patch)
	if !strings.Contains(string(pj), `"usesNonExemptEncryption":true`) || !strings.Contains(string(pj), `"id":"d-old"`) || created != 0 {
		t.Errorf("patch %s, created %d", pj, created)
	}
	if out := res.Content[0].(*mcp.TextContent).Text; !strings.Contains(out, "READY_FOR_BETA_TESTING") {
		t.Errorf("result: %s", out)
	}

	// A rejected declaration is not reused; a new one needs a description.
	declState = "REJECTED"
	if _, _, err := s.exportCompliance(context.Background(), nil, in); err == nil || !strings.Contains(err.Error(), "description") {
		t.Errorf("no description: %v", err)
	}
	in.Description = "VPN tunnel (WireGuard)"
	if _, _, err := s.exportCompliance(context.Background(), nil, in); err != nil || created != 1 {
		t.Errorf("new declaration: %v, created %d", err, created)
	}

	// Answers are never filled in.
	for _, bad := range []complianceIn{
		{Project: "app", Build: "202612081200", NonExemptEncryption: true},
		{Project: "app", Build: "202612081200", ThirdPartyCryptography: true},
		{Project: "app", Build: "202612081200", NonExemptEncryption: true, ThirdPartyCryptography: true, FrenchStore: true},
	} {
		if _, _, err := s.exportCompliance(context.Background(), nil, bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}
