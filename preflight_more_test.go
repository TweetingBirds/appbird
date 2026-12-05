package main

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	imgpng "image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// iconPNG is a size by size PNG, fully opaque or with a transparent corner.
func iconPNG(size int, opaque bool) string {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			img.Set(x, y, color.NRGBA{47, 128, 237, 255})
		}
	}
	if !opaque {
		img.Set(0, 0, color.NRGBA{})
	}
	var b bytes.Buffer
	imgpng.Encode(&b, img)
	return b.String()
}

func hasRule(list []preflightFinding, rule string) bool {
	for _, f := range list {
		if f.Rule == rule {
			return true
		}
	}
	return false
}

func findRule(list []preflightFinding, rule string) preflightFinding {
	for _, f := range list {
		if f.Rule == rule {
			return f
		}
	}
	return preflightFinding{}
}

func TestPreflightSubmissionChecks(t *testing.T) {
	dir := preflightRepo(t, map[string]string{
		"App/Web.swift":  "let web = UIWebView()\nstruct Feed { func go() { createPost(text) } }\n",
		"App/Info.plist": plist(`<key>CFBundleName</key><string>App</string>`),
		"App/App.xcodeproj/project.pbxproj": `TARGETED_DEVICE_FAMILY = "1,2";
INFOPLIST_KEY_UISupportedInterfaceOrientations_iPad = UIInterfaceOrientationPortrait;`,
		"App/Assets.xcassets/AppIcon.appiconset/Icon-1024.png": iconPNG(1024, false),
		"App/PrivacyInfo.xcprivacy":                            plist(`<key>NSPrivacyTracking</key><true/>`),
		"Frameworks/FBLPromises.xcframework/Info.plist":        plist(``),
	})
	code, r := preflightJSON(t, dir)
	must(t, code == 1, "exit %d", code)
	for _, want := range []string{"uiwebview", "app-store-icon", "sdk-privacy-manifest"} {
		must(t, hasRule(r.Problems, want), "%s problem: %s", want, rules(r.Problems))
	}
	contains(t, findRule(r.Problems, "app-store-icon").Message, "transparent pixels")
	must(t, findRule(r.Problems, "sdk-privacy-manifest").File == "Frameworks/FBLPromises.xcframework", "sdk at %+v", findRule(r.Problems, "sdk-privacy-manifest"))
	for _, want := range []string{"export-compliance", "privacy-policy-in-app", "privacy-manifest-collected-data", "privacy-manifest-tracking", "ugc-moderation", "ipad-orientations"} {
		must(t, hasRule(r.Warnings, want), "%s warning: %s", want, rules(r.Warnings))
	}
	must(t, findRule(r.Problems, "uiwebview").Guideline.ID == "ITMS-90809", "cites ITMS-90809")

	// A small icon, full-screen iPad, moderation and a signed SDK clear most of those.
	os.WriteFile(filepath.Join(dir, "App/Assets.xcassets/AppIcon.appiconset/Icon-1024.png"), []byte(iconPNG(512, true)), 0o644)
	os.WriteFile(filepath.Join(dir, "App/Report.swift"), []byte("func reportUser() {}\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "App/Info.plist"), []byte(plist(`<key>UIRequiresFullScreen</key><true/>`)), 0o644)
	os.WriteFile(filepath.Join(dir, "Frameworks/FBLPromises.xcframework/PrivacyInfo.xcprivacy"), []byte(plist(``)), 0o644)
	_, r = preflightJSON(t, dir)
	contains(t, findRule(r.Problems, "app-store-icon").Message, "512 pixels wide")
	for _, want := range []string{"ugc-moderation", "ipad-orientations", "sdk-privacy-manifest"} {
		must(t, hasRule(r.Passed, want), "%s passed: %s", want, rules(r.Passed))
	}
}

func TestPreflightSDKsFromPackageManagers(t *testing.T) {
	dir := preflightRepo(t, map[string]string{
		"App/A.swift": "import Foundation\n",
		"App.xcworkspace/xcshareddata/swiftpm/Package.resolved": `{"pins": [{"identity": "alamofire"}, {"identity": "swift-collections"}], "version": 2}`,
		"Podfile.lock": "PODS:\n  - SDWebImage (5.19.0):\n    - SDWebImage/Core\nDEPENDENCIES:\n  - Kingfisher\n",
	})
	_, r := preflightJSON(t, dir)
	f := findRule(r.Passed, "sdk-privacy-manifest")
	contains(t, f.Message, "alamofire")
	contains(t, f.Message, "SDWebImage")
	must(t, !strings.Contains(f.Message, "swift-collections") && !strings.Contains(f.Message, "Kingfisher"), "only listed SDKs: %s", f.Message)
}

func TestPreflightListingChecks(t *testing.T) {
	dir := preflightRepo(t, map[string]string{
		"appbird.json":                `{"bundle_id": "com.example.app"}`,
		"metadata/en-US/name.txt":     "Journal for iPhone\n",
		"metadata/en-US/keywords.txt": "diary,notes,instagram\n",
		"metadata/app_info.json":      `{"primary_category": "KIDS", "age_rating": {"kidsAgeBand": "FIVE_AND_UNDER"}}`,
		"metadata/subscriptions/com.example.app.pro/en-US/name.txt": "Pro\n",
		"App/Login.swift": `import FirebaseAnalytics
func signIn() { Auth.auth().signIn(withEmail: e, password: p) }
func buy() async throws { let p = try await Product.products(for: ["com.example.app.lifetime"]) }`,
	})
	_, r := preflightJSON(t, dir)
	for _, want := range []string{"metadata-trademark", "review-notes", "demo-account", "kids-third-party", "product-ids"} {
		must(t, hasRule(r.Warnings, want), "%s warning: %s", want, rules(r.Warnings))
	}
	var marks []string
	for _, f := range r.Warnings {
		if f.Rule == "metadata-trademark" {
			marks = append(marks, f.Guideline.ID)
		}
	}
	must(t, strings.Join(marks, " ") == "5.2.1 2.3.7", "Apple's mark then a competitor's: %v", marks)
	var products []string
	for _, f := range r.Warnings {
		if f.Rule == "product-ids" {
			products = append(products, f.Message)
		}
	}
	must(t, len(products) == 2, "missing and unknown product: %v", products)
	contains(t, products[0], "com.example.app.pro")
	contains(t, products[1], "com.example.app.lifetime")

	// Notes with a demo account, and the code naming the product the listing sells.
	os.MkdirAll(filepath.Join(dir, "metadata/review_information"), 0o755)
	os.WriteFile(filepath.Join(dir, "metadata/review_information/notes.txt"), []byte("Sign in with the demo account below.\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "App/Login.swift"), []byte(`func signIn() { Auth.auth().signIn(withEmail: e, password: p) }
func buy() async throws { let p = try await Product.products(for: ["com.example.app.pro"]) }`), 0o644)
	os.WriteFile(filepath.Join(dir, "metadata/en-US/name.txt"), []byte("Journal\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "metadata/en-US/keywords.txt"), []byte("diary,notes\n"), 0o644)
	_, r = preflightJSON(t, dir)
	for _, want := range []string{"metadata-text", "review-notes", "demo-account", "kids-third-party", "product-ids"} {
		must(t, hasRule(r.Passed, want), "%s passed: %s (warnings %s)", want, rules(r.Passed), rules(r.Warnings))
	}
}

func TestPreflightIPhoneDuoScreenshots(t *testing.T) {
	defer func() { clock = time.Now }()
	dir := preflightRepo(t, map[string]string{
		"appbird.json":                                   `{"bundle_id": "com.example.app"}`,
		"App/App.xcodeproj/project.pbxproj":              `TARGETED_DEVICE_FAMILY = "1,2";`,
		"metadata/screenshots/en-US/APP_IPHONE_67/1.png": png(1320, 2868, false, "a"),
	})
	clock = func() time.Time { return time.Date(2027, 3, 31, 12, 0, 0, 0, time.UTC) }
	_, r := preflightJSON(t, dir)
	must(t, hasRule(r.Warnings, "iphone-duo-screenshots"), "a warning until April 2027: %s", rules(r.Warnings))
	must(t, hasRule(r.Warnings, "ipad-screenshots"), "no iPad set: %s", rules(r.Warnings))
	contains(t, findRule(r.Warnings, "iphone-duo-screenshots").Message, "From April 2027")

	clock = func() time.Time { return time.Date(2027, 4, 1, 0, 0, 0, 0, time.UTC) }
	code, r := preflightJSON(t, dir)
	must(t, code == 1 && hasRule(r.Problems, "iphone-duo-screenshots"), "a rejection from April 2027: %s", rules(r.Problems))

	os.MkdirAll(filepath.Join(dir, "metadata/screenshots/en-US/APP_IPHONE_DUO"), 0o755)
	os.WriteFile(filepath.Join(dir, "metadata/screenshots/en-US/APP_IPHONE_DUO/1.png"), []byte(png(1320, 2868, false, "b")), 0o644)
	_, r = preflightJSON(t, dir)
	must(t, hasRule(r.Passed, "iphone-duo-screenshots"), "duo set passes: %s", rules(r.Passed))
}

func TestCheckWarnsAboutIPhoneDuo(t *testing.T) {
	defer func() { clock = time.Now }()
	e := setup(t, "PREPARE_FOR_SUBMISSION", "PREPARE_FOR_SUBMISSION")
	makeReady(e)
	clock = func() time.Time { return time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC) }
	code, out, _ := e.run("check")
	must(t, code == 0, "still ready:\n%s", out)
	contains(t, out, "! screenshots/en-US: There are iPhone screenshots but no iPhone Duo set")

	clock = func() time.Time { return time.Date(2027, 4, 2, 0, 0, 0, 0, time.UTC) }
	code, out, _ = e.run("check")
	must(t, code == 1, "not ready from April 2027:\n%s", out)
	contains(t, out, "✗ screenshots/en-US: There are iPhone screenshots but no iPhone Duo set")

	addShots(e, "ss2", "APP_IPHONE_DUO", "COMPLETE")
	code, out, _ = e.run("check")
	must(t, code == 0 && !strings.Contains(out, "iPhone Duo"), "duo set is there:\n%s", out)
}

func TestPreflightIncludesCheck(t *testing.T) {
	e := setup(t, "PREPARE_FOR_SUBMISSION", "PREPARE_FOR_SUBMISSION")
	e.fake.resources[[2]string{"apps", "app1"}]["primaryLocale"] = "en-US"
	os.WriteFile(filepath.Join(e.repo, "App.swift"), []byte("import SwiftUI\n"), 0o644)
	_, out, _ := e.run("preflight", "--json")
	var r preflightReport
	must(t, jsonUnmarshal(out, &r), "bad JSON: %s", out)
	must(t, r.Connect != nil && r.Connect.Checked, "checked App Store Connect: %+v", r.Connect)
	must(t, r.Connect.Submission == "first submission" && r.Connect.Version == "1.0", "version: %+v", r.Connect)
	for _, want := range []string{"connect-build", "connect-screenshots", "connect-app-info", "connect-review-details", "connect-price"} {
		must(t, hasRule(r.Problems, want), "%s problem: %s", want, rules(r.Problems))
	}
	contains(t, findRule(r.Problems, "connect-build").Message, "No build selected")
	must(t, findRule(r.Problems, "connect-build").Guideline.ID == "App Store Connect", "cites App Store Connect")
	must(t, hasRule(r.Passed, "connect-version"), "version passes: %s", rules(r.Passed))
	must(t, len(e.fake.writes()) == 0, "preflight only reads")

	makeReady(e)
	_, out, _ = e.run("preflight", "--json")
	r = preflightReport{}
	jsonUnmarshal(out, &r)
	for _, want := range []string{"connect-build", "connect-app-info", "connect-review-details", "connect-price", "connect-metadata"} {
		must(t, hasRule(r.Passed, want), "%s passed: %s (problems %s)", want, rules(r.Passed), rules(r.Problems))
	}

	// --offline, or no key, skips App Store Connect and says so.
	_, out, _ = e.run("preflight", "--offline")
	contains(t, out, "App Store Connect: Skipped (--offline).")
	t.Setenv("ASC_KEY_ID", "")
	_, out, _ = e.run("preflight")
	contains(t, out, "App Store Connect: Skipped: no App Store Connect API key")
}

func jsonUnmarshal(s string, v any) bool { return json.Unmarshal([]byte(s), v) == nil }
