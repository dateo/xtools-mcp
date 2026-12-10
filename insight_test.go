package main

import (
	"context"
	"encoding/base64"
	"fmt"
	"github.com/danielpaulus/go-ios/ios/nskeyedarchiver"
	"image"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"howett.net/plist"
)

func (f *fakePhone) sample(_ context.Context, udid string, pid int, d time.Duration) ([]perfSample, error) {
	f.calls = append(f.calls, fmt.Sprintf("sample %s %d %s", udid, pid, d))
	return f.samples, nil
}

func (f *fakePhone) crashReports(_ context.Context, udid, pattern string) ([]crashFile, error) {
	f.calls = append(f.calls, "crashes "+udid+" "+pattern)
	var out []crashFile
	for _, c := range f.crashes {
		if ok, _ := path.Match(pattern, c.Name); ok {
			out = append(out, c)
		}
	}
	return out, nil
}

func (f *fakePhone) listFiles(_ context.Context, udid, bundleID, dir string) ([]fileEntry, error) {
	f.calls = append(f.calls, "list "+bundleID+" "+dir)
	prefix := strings.TrimSuffix(dir, "/") + "/"
	var out []fileEntry
	seen := map[string]bool{}
	for p, data := range f.files {
		rest, ok := strings.CutPrefix(p, prefix)
		if !ok || rest == "" {
			continue
		}
		name, sub, isDir := strings.Cut(rest, "/")
		if seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, fileEntry{Name: name, Dir: isDir || sub != "", Size: int64(len(data))})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (f *fakePhone) readFile(_ context.Context, udid, bundleID, p string, offset, limit int64) ([]byte, int64, error) {
	f.calls = append(f.calls, fmt.Sprintf("read %s %s %d", bundleID, p, offset))
	if p == "/" {
		return nil, 0, errIsDir
	}
	if _, ok := f.files[p+"/"]; ok {
		return nil, 0, errIsDir
	}
	data, ok := f.files[p]
	if !ok {
		return nil, 0, os.ErrNotExist
	}
	end := min(int64(len(data)), offset+limit)
	return data[offset:end], int64(len(data)), nil
}

// A Swift fatalError as iOS 18 reports it, shortened.
const ipsCrash = `{"app_name":"Example","timestamp":"2026-12-10 10:00:00.00 +0100","app_version":"1.0","bundleID":"XTL-ABCD1234.com.example.app","bug_type":"309","os_version":"iPhone OS 27.2 (24C5)"}
{"procName":"Example","exception":{"type":"EXC_BREAKPOINT","signal":"SIGTRAP","subtype":"0x0000000100000f70"},
"termination":{"namespace":"SIGNAL","indicator":"Trace/BPT trap: 5","reasons":[]},
"asi":{"libswiftCore.dylib":["Example/Model.swift:12: Fatal error: Index out of range"]},
"faultingThread":0,
"threads":[{"triggered":true,"queue":"com.apple.main-thread","frames":[
 {"imageOffset":3952,"imageIndex":1},
 {"imageOffset":1234,"imageIndex":0,"symbol":"_assertionFailure","symbolLocation":40}]}],
"usedImages":[{"base":6442450944,"uuid":"00000000-0000-0000-0000-000000000000","name":"libswiftCore.dylib"},
 {"base":4294967296,"uuid":"7f2c2efa-311a-3bd2-8c49-a9c95d4dfa49","name":"Example","path":"/private/var/containers/Bundle/Application/X/Example.app/Example"}]}`

// machoFixture puts Go's own Mach-O test executable (LC_UUID
// 7F2C2EFA-311A-3BD2-8C49-A9C95D4DFA49, _main at 0x100000f60) where
// SwiftPM leaves the app's binary.
func machoFixture(t *testing.T, project string) {
	t.Helper()
	b64, err := os.ReadFile(filepath.Join(runtime.GOROOT(), "src", "debug", "macho", "testdata", "clang-amd64-darwin-exec-with-rpath.base64"))
	if err != nil {
		t.Skip("no Mach-O test data in GOROOT:", err)
	}
	exe, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(string(b64)), ""))
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(project, ".build", "arm64-apple-ios", "debug")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Example"), exe, 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestCrashesSymbolicatesTheAppsFrames(t *testing.T) {
	cs, f, log := deviceServer(t)
	f.crashes = []crashFile{
		{"Example-2026-12-09-080000.ips", []byte("old report")},
		{"Example-2026-12-10-100000.ips", []byte(ipsCrash)},
		{"Other-2026-12-10-110000.ips", []byte("not ours")},
	}
	out, isErr := call(t, cs, "crashes", map[string]any{"project": "app"})
	if isErr {
		t.Fatal(out)
	}
	for _, want := range []string{
		"2 crash report(s) of Example",
		"no build of it in .build",
		"== Example-2026-12-10-100000.ips",
		"Exception: EXC_BREAKPOINT (SIGTRAP)",
		"Message (libswiftCore.dylib): Example/Model.swift:12: Fatal error: Index out of range",
		"_assertionFailure + 40",
		"+0xf70",
		"Older: Example-2026-12-09-080000.ips",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "not ours") || !slices.Contains(f.calls, "crashes "+udid+" Example*") {
		t.Errorf("calls %v\n%s", f.calls, out)
	}

	// With the binary in .build, the app's frame gets its function.
	machoFixture(t, filepath.Join(filepath.Dir(log), "app"))
	out, _ = call(t, cs, "crashes", map[string]any{"project": "app", "count": 2})
	if !strings.Contains(out, "main + 16") || !strings.Contains(out, "old report") {
		t.Errorf("not symbolicated or not both:\n%s", out)
	}
	if _, isErr := call(t, cs, "crashes", map[string]any{"project": "app", "count": 9}); !isErr {
		t.Error("count 9 must be refused")
	}
	f.crashes = nil
	if out, _ := call(t, cs, "crashes", map[string]any{"project": "app"}); !strings.Contains(out, "No crash reports") {
		t.Error(out)
	}
}

func TestSymbolizerOutput(t *testing.T) {
	s := &symbolizer{}
	got := s.parseSymbolizer("$s7Example5ModelV4loadyyF\n/src/Sources/Example/Model.swift:12:9\n\n??\n??:0:0\n", 2)
	if len(got) != 2 || got[0] != "$s7Example5ModelV4loadyyF (/src/Sources/Example/Model.swift:12)" || got[1] != "" {
		t.Fatalf("got %q", got)
	}
	if s.parseSymbolizer("a\nb:1:2\n", 2) != nil {
		t.Error("a count mismatch must give nil")
	}
	syms := []symbol{{0x100, "a"}, {0x200, "b"}}
	if n, off, ok := nearest(syms, 0x210); !ok || n != "b" || off != 0x10 {
		t.Errorf("nearest %s %d %v", n, off, ok)
	}
	if _, _, ok := nearest(syms, 0x50); ok {
		t.Error("an address before every symbol must not resolve")
	}
	names := []string{"Example-2026-01-02-030405.ips", "Example.watchdog-2026-12-01-000000.ips", "Example-2025-12-31-235959.ips"}
	crashNewestFirst(names)
	if names[0] != "Example.watchdog-2026-12-01-000000.ips" || names[2] != "Example-2025-12-31-235959.ips" {
		t.Errorf("order %v", names)
	}
}

func TestCrashSummaryOfOtherReports(t *testing.T) {
	big := strings.Repeat("x", maxRawCrash+100)
	out := crashSummary("JetsamEvent.ips", []byte(big), nil)
	if !strings.Contains(out, "(cut)") || len(out) > maxRawCrash+200 {
		t.Errorf("not cut: %d bytes", len(out))
	}
}

func TestAppFiles(t *testing.T) {
	cs, f, _ := deviceServer(t)
	prefs, err := plist.Marshal(map[string]any{"token": "abc", "count": 3}, plist.BinaryFormat)
	if err != nil {
		t.Fatal(err)
	}
	f.files = map[string][]byte{
		"/Documents/":           nil,
		"/Documents/notes.json": []byte(`{"a":1}`),
		"/Library/Preferences/com.example.app.plist":   prefs,
		"/Library/Application Support/db.sqlite":       []byte("SQLite format 3\x00rest"),
		"/Library/Application Support/blob.bin":        {0xff, 0xfe, 0x00, 0x01},
		"/Library/Application Support/big.txt":         []byte(strings.Repeat("y", maxFileBytes+10)),
		"/Library/Application Support/":                nil,
		"/Library/":                                    nil,
		"/Library/Preferences/":                        nil,
		"/tmp/":                                        nil,
		"/Library/Application Support/nested/deep.txt": []byte("deep"),
	}
	out, isErr := call(t, cs, "app_files", map[string]any{"project": "app"})
	if isErr || !strings.Contains(out, "Documents/") || !strings.Contains(out, "Library/") {
		t.Fatalf("root: %v\n%s", isErr, out)
	}
	out, _ = call(t, cs, "app_files", map[string]any{"project": "app", "path": "Documents/../Documents/notes.json"})
	if !strings.Contains(out, `{"a":1}`) {
		t.Errorf("json: %s", out)
	}
	out, _ = call(t, cs, "app_files", map[string]any{"project": "app", "path": "/Library/Preferences/com.example.app.plist"})
	if !strings.Contains(out, "<key>token</key>") || !strings.Contains(out, "binary plist") {
		t.Errorf("plist: %s", out)
	}
	out, _ = call(t, cs, "app_files", map[string]any{"project": "app", "path": "/Library/Application Support/db.sqlite"})
	if !strings.Contains(out, "SQLite database") {
		t.Errorf("sqlite: %s", out)
	}
	out, _ = call(t, cs, "app_files", map[string]any{"project": "app", "path": "/Library/Application Support/blob.bin"})
	if !strings.Contains(out, "ff fe 00 01") {
		t.Errorf("binary: %s", out)
	}
	out, _ = call(t, cs, "app_files", map[string]any{"project": "app", "path": "/Library/Application Support/big.txt"})
	if !strings.Contains(out, fmt.Sprintf("showing bytes 0 to %d", maxFileBytes)) {
		t.Errorf("big: %.200s", out)
	}
	out, _ = call(t, cs, "app_files", map[string]any{"project": "app", "path": "/Library/Application Support/big.txt", "offset": maxFileBytes})
	if !strings.Contains(out, "yyyyyyyyyy") || strings.Contains(out, "yyyyyyyyyyy") {
		t.Errorf("offset: %.300s", out)
	}
	// ".." stays inside the container.
	call(t, cs, "app_files", map[string]any{"project": "app", "path": "../../etc/passwd"})
	if !slices.Contains(f.calls, "read XTL-ABCD1234.com.example.app /etc/passwd 0") {
		t.Errorf("calls %v", f.calls)
	}
	if _, isErr := call(t, cs, "app_files", map[string]any{"project": "app", "path": "/missing"}); !isErr {
		t.Error("a missing file must be an error")
	}
}

func TestPerf(t *testing.T) {
	cs, f, _ := deviceServer(t)
	f.samples = []perfSample{
		{At: time.Second, CPU: 10, Footprint: 50e6, Resident: 80e6, Threads: 8},
		{At: 2 * time.Second, CPU: 90, Footprint: 70e6, Resident: 90e6, Threads: 9},
	}
	out, isErr := call(t, cs, "perf", map[string]any{"project": "app", "seconds": 5})
	if isErr {
		t.Fatal(out)
	}
	for _, want := range []string{"Example (process 42), 2 samples", "50.0% on average, 90.0% at most", "50.0 MB at first, 70.0 MB at the end (+20.0 MB)"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	if !slices.Contains(f.calls, "sample "+udid+" 42 5s") {
		t.Errorf("calls %v", f.calls)
	}
	if _, isErr := call(t, cs, "perf", map[string]any{"project": "app", "seconds": 600}); !isErr {
		t.Error("600 seconds must be refused")
	}
	f.procs = nil
	if out, isErr := call(t, cs, "perf", map[string]any{"project": "app"}); !isErr || !strings.Contains(out, "not running") {
		t.Errorf("%v %s", isErr, out)
	}
}

func TestProcessSample(t *testing.T) {
	names := []string{"pid", "cpuUsage", "physFootprint", "memResidentSize", "threadCount"}
	payload := []interface{}{[]interface{}{
		map[string]interface{}{"Type": uint64(41)},
		map[string]interface{}{"Processes": map[string]interface{}{
			"1":          []interface{}{uint64(1), 0.5, uint64(1), uint64(2), uint64(3)},
			"uint64{42}": []interface{}{int64(42), 12.5, uint64(30e6), uint64(40e6), int32(7)},
		}},
	}}
	s, ok := processSample(payload, names, 42)
	if !ok || s.CPU != 12.5 || s.Footprint != 30e6 || s.Resident != 40e6 || s.Threads != 7 {
		t.Fatalf("%v %+v", ok, s)
	}
	if _, ok := processSample(payload, names, 7); ok {
		t.Error("an absent pid must not give a sample")
	}
	if _, ok := processSample(nil, names, 42); ok {
		t.Error("an empty payload must not give a sample")
	}
}

const tsv = "level\tpage_num\tblock_num\tpar_num\tline_num\tword_num\tleft\ttop\twidth\theight\tconf\ttext\n" +
	"1\t1\t0\t0\t0\t0\t0\t0\t100\t200\t-1\t\n" +
	"5\t1\t1\t1\t1\t1\t10\t20\t30\t10\t95.0\tSign\n" +
	"5\t1\t1\t1\t1\t2\t45\t20\t15\t10\t93.0\tin\n" +
	"5\t1\t2\t1\t1\t1\t10\t150\t40\t12\t90.0\tSettings\n" +
	"5\t1\t3\t1\t1\t1\t10\t180\t40\t12\t88.0\tSign-in\n" +
	"5\t1\t3\t1\t1\t2\t55\t180\t40\t12\t88.0\toptions\n" +
	"5\t1\t4\t1\t1\t1\t60\t100\t20\t10\t91.0\tSign\n"

func TestParseTSVAndMatch(t *testing.T) {
	ls := parseTSV(tsv)
	if len(ls) != 4 || ls[0].Text != "Sign in" || ls[0].Box != image.Rect(10, 20, 60, 30) || ls[0].Conf != 94 {
		t.Fatalf("%+v", ls)
	}
	if c := ls[0].center(); c != image.Pt(35, 25) {
		t.Errorf("center %v", c)
	}
	m := matchLines(ls, "SIGN  IN")
	if len(m) != 1 || m[0].Text != "Sign in" {
		t.Errorf("match %+v", m)
	}
	if m := matchLines(ls, "sign"); len(m) != 3 || m[0].Text != "Sign" {
		t.Errorf("exact first: %+v", m)
	}
}

// ocrServer is a device server whose tesseract prints the TSV above.
func ocrServer(t *testing.T) (*fakePhone, func(name string, args map[string]any) (string, bool)) {
	t.Helper()
	cs, f, _ := deviceServer(t)
	return f, func(name string, args map[string]any) (string, bool) { return call(t, cs, name, args) }
}

func TestFindAndTapText(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "tesseract")
	body := "#!/bin/sh\nif [ \"$1\" = --list-langs ]; then printf 'List of available languages (2):\\neng\\nosd\\n'; exit 0; fi\ncat <<'EOF'\n" + tsv + "EOF\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	f, do := ocrServer(t)
	out, isErr := do("find", map[string]any{})
	if isErr || !strings.Contains(out, `"Sign in" at 35, 25`) || !strings.Contains(out, "4 line(s)") {
		t.Fatalf("%v %s", isErr, out)
	}
	out, _ = do("find", map[string]any{"text": "nothing"})
	if !strings.Contains(out, `No line contains "nothing"`) {
		t.Errorf("%s", out)
	}
	out, isErr = do("tap_text", map[string]any{"text": "settings"})
	if isErr || !strings.Contains(out, `Tapped "Settings" at 30, 156.`) {
		t.Fatalf("%v %s", isErr, out)
	}
	if got := f.calls[len(f.calls)-1]; got != "touch "+udid+" 0.305,0.782 -> 0.305,0.782 (1 points) 60ms edge 0" {
		t.Errorf("touch %s", got)
	}
	// "Sign" matches exactly once and partly twice: the exact one wins.
	if out, isErr := do("tap_text", map[string]any{"text": "Sign"}); isErr || !strings.Contains(out, `Tapped "Sign" at 70, 105`) {
		t.Errorf("%v %s", isErr, out)
	}
	if out, isErr := do("tap_text", map[string]any{"text": "in"}); !isErr || !strings.Contains(out, "pass index") {
		t.Errorf("ambiguous: %v %s", isErr, out)
	}
	if out, isErr := do("tap_text", map[string]any{"text": "in", "index": 3}); isErr || !strings.Contains(out, "Sign-in options") {
		t.Errorf("index 3: %v %s", isErr, out)
	}
	if out, isErr := do("tap_text", map[string]any{"text": "Logout"}); !isErr || !strings.Contains(out, "the screen shows") {
		t.Errorf("none: %v %s", isErr, out)
	}
}

func TestLeases(t *testing.T) {
	now := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	l := newLeases(5 * time.Minute)
	l.now = func() time.Time { return now }
	if err := l.take(udid, "a", "claude-code", "tap"); err != nil {
		t.Fatal(err)
	}
	if err := l.take(udid, "a", "claude-code", "swipe"); err != nil {
		t.Fatal("the holder must keep acting:", err)
	}
	err := l.take(udid, "b", "claude-code", "launch")
	if err == nil || !strings.Contains(err.Error(), "in use by another session (claude-code, last swipe at 10:00:00); it is free at 10:05:00") {
		t.Fatalf("got %v", err)
	}
	if err := l.take("other-device-000000000", "b", "", "tap"); err != nil {
		t.Error("another device is free:", err)
	}
	now = now.Add(5 * time.Minute)
	if err := l.take(udid, "b", "", "launch"); err != nil {
		t.Error("an idle lease must end:", err)
	}
	if n := l.release("b"); n != 2 {
		t.Errorf("released %d", n)
	}
	l.alive = func(s string) bool { return s != "gone" }
	_ = l.take(udid, "gone", "", "tap")
	if err := l.take(udid, "c", "", "tap"); err != nil {
		t.Error("a closed session's lease must end:", err)
	}
	if st := l.status(); len(st) != 1 || st[udid].session != "c" {
		t.Errorf("status %+v", st)
	}
}

func TestActingToolsTakeTheLease(t *testing.T) {
	cs, _, _ := deviceServer(t)
	if out, isErr := call(t, cs, "tap", map[string]any{"x": 1, "y": 1}); isErr {
		t.Fatal(out)
	}
	out, _ := call(t, cs, "status", map[string]any{})
	if !strings.Contains(out, "held by a session (test) since its tap") {
		t.Errorf("status:\n%s", out)
	}
	if out, _ := call(t, cs, "release_device", map[string]any{}); !strings.Contains(out, "Released 1 device(s).") {
		t.Error(out)
	}
	if out, _ := call(t, cs, "release_device", map[string]any{}); !strings.Contains(out, "held no device") {
		t.Error(out)
	}
}

func TestDescribePayload(t *testing.T) {
	got := describePayload([]interface{}{[]interface{}{
		map[string]interface{}{"Type": 7, "Processes": map[string]interface{}{"uint64{5}": []interface{}{1}}},
		"x",
	}})
	if got != `[map{Processes,Type=7} Processes[uint64{5}]=[]interface {} string]` {
		t.Errorf("got %s", got)
	}
	if describePayload(nil) != "empty" {
		t.Error("nil payload")
	}
}

func TestProcessSampleFromTapMessage(t *testing.T) {
	msg := nskeyedarchiver.DTActivityTraceTapMessage{DTTapMessagePlist: map[string]interface{}{
		"Processes": map[string]interface{}{"uint64{7}": []interface{}{uint64(7), 12.5, uint64(4096)}},
	}}
	s, ok := processSample([]interface{}{msg}, []string{"pid", "cpuUsage", "physFootprint"}, 7)
	if !ok || s.CPU != 12.5 || s.Footprint != 4096 {
		t.Fatalf("%v %+v", ok, s)
	}
	if d := describePayload([]interface{}{msg}); !strings.HasPrefix(d, "tapmap{Processes}") {
		t.Errorf("describe %s", d)
	}
}

func TestProcessSampleFromBytes(t *testing.T) {
	b, err := plist.Marshal([]interface{}{map[string]interface{}{
		"Processes": map[string]interface{}{"9": []interface{}{9, 3.0}},
	}}, plist.BinaryFormat)
	if err != nil {
		t.Fatal(err)
	}
	s, ok := processSample([]interface{}{b}, []string{"pid", "cpuUsage"}, 9)
	if !ok || s.CPU != 3 {
		t.Fatalf("%v %+v", ok, s)
	}
	if d := describePayload([]interface{}{[]byte("xyz")}); !strings.HasPrefix(d, "3 bytes 78797a (archive:") {
		t.Errorf("describe %s", d)
	}
}
