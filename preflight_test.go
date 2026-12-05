package main

import (
	"bytes"
	"encoding/json"
	"image"
	imgpng "image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// preflightRepo writes files (path -> content) into a new repo folder and returns it.
func preflightRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for rel, text := range files {
		path := filepath.Join(dir, rel)
		os.MkdirAll(filepath.Dir(path), 0o755)
		os.WriteFile(path, []byte(text), 0o644)
	}
	return dir
}

func plist(body string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>` + body + `</dict></plist>`
}

func runPreflightIn(t *testing.T, dir string, args ...string) (int, string, string) {
	t.Helper()
	t.Setenv("GITHUB_STEP_SUMMARY", "")
	t.Setenv("APPBIRD_NO_UPDATE_CHECK", "1")
	old, _ := os.Getwd()
	os.Chdir(dir)
	defer os.Chdir(old)
	var out, errb bytes.Buffer
	code := run(append([]string{"preflight"}, args...), strings.NewReader(""), &out, &errb)
	return code, out.String(), errb.String()
}

func preflightJSON(t *testing.T, dir string, args ...string) (int, preflightReport) {
	t.Helper()
	code, out, stderr := runPreflightIn(t, dir, append(args, "--json")...)
	var r preflightReport
	must(t, json.Unmarshal([]byte(out), &r) == nil, "bad JSON: %s%s", out, stderr)
	return code, r
}

func rules(fs []preflightFinding) string {
	var out []string
	for _, f := range fs {
		out = append(out, f.Rule)
	}
	return strings.Join(out, " ")
}

func TestPreflightCleanApp(t *testing.T) {
	dir := preflightRepo(t, map[string]string{
		"App/ContentView.swift": `import SwiftUI
struct ContentView: View {
    @AppStorage("count") var count = 0
    var body: some View { Text("Hello") }
}`,
		"App/Settings.swift": `let privacyPolicy = URL(string: "https://example.com/privacy")!`,
		"App/Info.plist": plist(`<key>CFBundleName</key><string>App</string>
<key>ITSAppUsesNonExemptEncryption</key><false/>`),
		"App/Assets.xcassets/AppIcon.appiconset/Icon-1024.png": iconPNG(1024, true),
		"App/PrivacyInfo.xcprivacy": plist(`<key>NSPrivacyCollectedDataTypes</key><array/>
<key>NSPrivacyAccessedAPITypes</key><array><dict>
<key>NSPrivacyAccessedAPIType</key><string>NSPrivacyAccessedAPICategoryUserDefaults</string>
<key>NSPrivacyAccessedAPITypeReasons</key><array><string>CA92.1</string></array></dict></array>`),
	})
	code, out, stderr := runPreflightIn(t, dir)
	must(t, code == 0, "exit %d: %s%s", code, out, stderr)
	contains(t, out, "No likely rejections found.")
	must(t, !strings.Contains(out, "Worth a look"), "no warnings expected:\n%s", out)

	_, r := preflightJSON(t, dir)
	for _, want := range []string{"uiwebview", "app-store-icon", "export-compliance", "privacy-policy-in-app", "privacy-manifest-collected-data"} {
		must(t, strings.Contains(" "+rules(r.Passed)+" ", " "+want+" "), "%s passed: %s", want, rules(r.Passed))
	}
}

func TestPreflightFindsLikelyRejections(t *testing.T) {
	dir := preflightRepo(t, map[string]string{
		"App/Scanner.swift": `import AVFoundation
// CNContactStore in a comment doesn't count
final class Scanner {
    let session = AVCaptureSession()
    func start() {
        CLLocationManager().requestWhenInUseAuthorization()
        UserDefaults.standard.set(true, forKey: "seen")
        Auth.auth().createUser(withEmail: email, password: password)
        GIDSignIn.sharedInstance.signIn(withPresenting: vc)
        #if DEBUG
        let local = "http://localhost:8080"
        #endif
    }
}`,
		"App.xcodeproj/project.pbxproj": "INFOPLIST_KEY_NSCameraUsageDescription = \"Needs camera\";\n",
		"App/Info.plist":                plist(`<key>UIBackgroundModes</key><array><string>audio</string></array>`),
		"AppTests/Tests.swift":          `let store = HKHealthStore()`,
	})
	code, r := preflightJSON(t, dir)
	must(t, code == 1, "problems exit 1, got %d", code)
	must(t, rules(r.Problems) == "usage-string.location privacy-manifest.UserDefaults", "problems: %s", rules(r.Problems))
	for _, want := range []string{"vague-usage-string.camera", "account-deletion", "sign-in-with-apple", "background-mode.audio"} {
		must(t, strings.Contains(rules(r.Warnings), want), "want %s in %s", want, rules(r.Warnings))
	}
	ws := rules(r.Warnings)
	must(t, !strings.Contains(ws, "local-server"), "#if DEBUG code is skipped: %s", ws)
	must(t, !strings.Contains(rules(r.Problems), "health"), "test folders are skipped")
	loc := r.Problems[0]
	must(t, loc.File == "App/Scanner.swift" && loc.Line == 6, "location: %s", loc.Where())
	must(t, loc.Guideline != nil && loc.Guideline.ID == "5.1.1" &&
		loc.Guideline.URL == "https://developer.apple.com/app-store/review/guidelines/#5.1.1", "guideline: %+v", loc.Guideline)
	must(t, strings.Contains(loc.Guideline.Quote, "purpose strings"), "quotes the guideline: %q", loc.Guideline.Quote)
}

func TestPreflightIgnoresFromConfig(t *testing.T) {
	dir := preflightRepo(t, map[string]string{
		"appbird.json": `{"bundle_id": "com.example.app", "preflight": {"ignore": [
			{"rule": "privacy-manifest.*", "reason": "Manifest comes from a build phase."},
			{"rule": "account-deletion", "file": "Legacy/", "reason": "Old sign-up screen, never shown."},
			{"rule": "third-party-ai", "reason": "Removed."}
		]}}`,
		"Legacy/SignUp.swift": `func go() { Auth.auth().createUser(withEmail: e, password: p) }`,
		"App/Store.swift":     `func save() { UserDefaults.standard.set(1, forKey: "k") }`,
	})
	code, r := preflightJSON(t, dir)
	must(t, code == 0, "everything ignored, got exit %d: %+v", code, r.Problems)
	must(t, r.App == "com.example.app", "app: %q", r.App)
	must(t, rules(r.Ignored) == "privacy-manifest.UserDefaults account-deletion", "ignored: %s", rules(r.Ignored))
	must(t, r.Ignored[0].Ignored == "Manifest comes from a build phase.", "reason kept: %q", r.Ignored[0].Ignored)
	must(t, len(r.UnusedIgnores) == 1 && r.UnusedIgnores[0].Rule == "third-party-ai", "unused: %+v", r.UnusedIgnores)

	// A file filter that doesn't match leaves the finding in place.
	os.WriteFile(filepath.Join(dir, "appbird.json"), []byte(`{"bundle_id": "com.example.app", "preflight": {"ignore": [
		{"rule": "account-deletion", "file": "Other/*.swift", "reason": "x"}]}}`), 0o644)
	_, r = preflightJSON(t, dir)
	must(t, strings.Contains(rules(r.Warnings), "account-deletion"), "not ignored: %s", rules(r.Warnings))
}

func TestPreflightMetadataAndMac(t *testing.T) {
	dir := preflightRepo(t, map[string]string{
		"appbird.macos.json":                   `{"bundle_id": "com.example.mac", "platform": "MAC_OS", "metadata_dir": "metadata-macos"}`,
		"metadata-macos/en-US/description.txt": "Lorem ipsum. Also on Android.\n",
		"metadata-macos/en-US/subtitle.txt":    "Now 50% off\n",
		"metadata-macos/en-US/name.txt":        "Mac App Beta\n",
	})
	code, r := preflightJSON(t, dir)
	must(t, code == 1, "exit %d", code)
	must(t, rules(r.Problems) == "mac-sandbox metadata-other-platform metadata-placeholder", "problems: %s", rules(r.Problems))
	must(t, strings.Contains(rules(r.Warnings), "metadata-beta") && strings.Contains(rules(r.Warnings), "metadata-price"), "warnings: %s", rules(r.Warnings))

	os.WriteFile(filepath.Join(dir, "Mac.entitlements"), []byte(plist(`<key>com.apple.security.app-sandbox</key><true/>`)), 0o644)
	_, r = preflightJSON(t, dir)
	must(t, !strings.Contains(rules(r.Problems), "mac-sandbox"), "sandboxed now: %s", rules(r.Problems))
}

func TestPreflightReports(t *testing.T) {
	dir := preflightRepo(t, map[string]string{
		"App/Cam.swift": `let s = AVCaptureSession() // camera (scan “receipts”)`,
	})
	out := t.TempDir()
	md, html, pdf := filepath.Join(out, "r.md"), filepath.Join(out, "r.html"), filepath.Join(out, "r.pdf")
	code, stdout, stderr := runPreflightIn(t, dir, "--report", md, "--report", html, "--report", pdf)
	must(t, code == 1, "exit %d: %s%s", code, stdout, stderr)
	contains(t, stderr, "Wrote "+pdf)

	m, _ := os.ReadFile(md)
	contains(t, string(m), "### ❌ [5.1.1 Data Collection and Storage: permission](https://developer.apple.com/app-store/review/guidelines/#5.1.1)")
	contains(t, string(m), "Rule: `usage-string.camera`")
	h, _ := os.ReadFile(html)
	contains(t, string(h), `<a href="https://developer.apple.com/app-store/review/guidelines/#5.1.1">5.1.1 Data Collection`)
	contains(t, string(h), "<svg")
	p, _ := os.ReadFile(pdf)
	must(t, bytes.HasPrefix(p, []byte("%PDF-1.4")) && bytes.HasSuffix(p, []byte("%%EOF\n")), "a PDF")
	contains(t, string(p), "/URI (https://developer.apple.com/app-store/review/guidelines/#5.1.1)")

	code, _, stderr = runPreflightIn(t, dir, "--report", filepath.Join(out, "r.docx"))
	must(t, code == 2, "unknown format exit 2, got %d", code)
	contains(t, stderr, "End it in .md, .html or .pdf")
}

func TestPDFWrapAndEncode(t *testing.T) {
	lines := pdfWrap("one two three four five six seven", false, 10, 60)
	must(t, len(lines) > 1, "wraps: %q", lines)
	for _, l := range lines {
		must(t, pdfWidth(l, false, 10) <= 60, "fits: %q", l)
	}
	must(t, pdfEscape("a (b) \\ “c” ✗") == `a \(b\) \\ `+"\x93c\x94 ?", "escape: %q", pdfEscape("a (b) \\ “c” ✗"))
	long := pdfWrap(strings.Repeat("x", 200), false, 10, 60)
	must(t, len(long) > 3, "splits long words: %d", len(long))
}

func TestGuidelineLookup(t *testing.T) {
	g, ok := guidelineFor("2.4.5(i)")
	must(t, ok && g.ID == "2.4.5", "falls back to the section: %+v", g)
	g, _ = guidelineFor("5.1.1(v)")
	must(t, g.URL == guidelinesURL+"#5.1.1", "lettered parts link to their section: %s", g.URL)
	_, ok = guidelineFor("9.9")
	must(t, !ok, "unknown")
}

func TestPreflightFindsAppIconAndName(t *testing.T) {
	var small, big bytes.Buffer
	imgpng.Encode(&small, image.NewRGBA(image.Rect(0, 0, 60, 60)))
	imgpng.Encode(&big, image.NewRGBA(image.Rect(0, 0, 1024, 1024)))
	dir := preflightRepo(t, map[string]string{
		"appbird.json":            `{"bundle_id": "com.example.app"}`,
		"metadata/en-US/name.txt": "Journal\n",
		"App/Assets.xcassets/AppIcon.appiconset/Icon-60.png":   small.String(),
		"App/Assets.xcassets/AppIcon.appiconset/Icon-1024.png": big.String(),
		"App/Assets.xcassets/AltIcon.appiconset/Alt-2048.png":  big.String(),
	})
	_, r := preflightJSON(t, dir)
	must(t, r.AppName == "Journal", "name: %q", r.AppName)
	must(t, r.AppIcon == "App/Assets.xcassets/AppIcon.appiconset/Icon-1024.png", "the largest AppIcon image: %q", r.AppIcon)
}
