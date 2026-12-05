package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// The checks here look past the code at what a submission needs: the App Store icon, export
// compliance, review notes, screenshots for each device, SDK privacy manifests, and the
// listing's words and products.

// iPhone Duo screenshots (APP_IPHONE_DUO) become a submission requirement for iPhone apps in
// April 2027. Until then a missing set is a warning; from then on it's a problem.
var iphoneDuoRequiredFrom = time.Date(2027, time.April, 1, 0, 0, 0, 0, time.UTC)

// clock is the current time; tests replace it.
var clock = time.Now

// iphoneDuoMessage reports a missing iPhone Duo set as a warning or, from April 2027, a problem.
func iphoneDuoMessage() (problem bool, msg string) {
	if clock().Before(iphoneDuoRequiredFrom) {
		return false, "There are iPhone screenshots but no iPhone Duo set (APP_IPHONE_DUO). From April 2027 iPhone apps need one, and submissions without it will be rejected."
	}
	return true, "There are iPhone screenshots but no iPhone Duo set (APP_IPHONE_DUO). iPhone apps need one since April 2027."
}

var (
	literalRe        = regexp.MustCompile(`"([A-Za-z0-9][A-Za-z0-9_.\-]{2,120})"`)
	purchaseLineRe   = regexp.MustCompile(`Product\.products\(for|productIdentifiers|SKProductsRequest|products\(for:|Purchases\.shared\.(getProducts|products)|ProductView\(id|SubscriptionStoreView\(groupID|StoreView\(ids|productIDs|productIds|ProductID|productID\s*[:=]`)
	appleTrademarkRe = regexp.MustCompile(`\b(Apple|iPhone|iPad|iOS|iPadOS|macOS|watchOS|visionOS|Apple Watch|App Store|Siri|FaceTime|iMessage|AirPods|iCloud|CarPlay|HealthKit|Apple Pay|Vision Pro)\b`)
	// Well-known app and brand names that keyword stuffing tends to borrow.
	competitorRe = regexp.MustCompile(`(?i)\b(instagram|tiktok|whatsapp|facebook|youtube|snapchat|spotify|netflix|uber|chatgpt|openai|gemini|google|amazon|twitter|telegram|pinterest|reddit|discord|zoom|duolingo|candy crush|minecraft|roblox|fortnite|pokemon|notion|evernote|dropbox|tinder|airbnb|paypal|venmo|shazam|strava|fitbit)\b`)
)

// collectLiterals remembers the string literals in the app's source, for matching product IDs.
func (s *preflightScan) collectLiterals(line, rel string, n int) {
	if !strings.Contains(line, `"`) || len(s.literals) > 100000 {
		return
	}
	purchase := purchaseLineRe.MatchString(line)
	for _, m := range literalRe.FindAllStringSubmatch(line, -1) {
		s.literals[m[1]] = true
		if purchase {
			if _, ok := s.purchaseIDs[m[1]]; !ok {
				s.purchaseIDs[m[1]] = spot{rel, n}
			}
		}
	}
}

// Apple's list of commonly used third-party SDKs that must ship a privacy manifest (and, as
// binaries, a signature): https://developer.apple.com/support/third-party-SDK-requirements/
var manifestSDKs = setOf("abseil", "afnetworking", "alamofire", "appauth", "boringssl", "boringssl-grpc",
	"capacitor", "charts", "connectivity_plus", "cordova", "device_info_plus", "dkimagepickercontroller",
	"dkphotogallery", "fbaemkit", "fblpromises", "fbsdkcorekit", "fbsdkcorekit_basics", "fbsdkloginkit",
	"fbsdksharekit", "file_picker", "firebaseabtesting", "firebaseauth", "firebasecore",
	"firebasecorediagnostics", "firebasecoreextension", "firebasecoreinternal", "firebasecrashlytics",
	"firebasedynamiclinks", "firebasefirestore", "firebaseinstallations", "firebasemessaging",
	"firebaseremoteconfig", "flutter", "flutter_inappwebview", "flutter_local_notifications", "fluttertoast",
	"fmdb", "geolocator_apple", "googledatatransport", "googlesignin", "googletoolboxformac",
	"googleutilities", "grpcpp", "gtmappauth", "gtmsessionfetcher", "hermes", "image_picker_ios",
	"iqkeyboardmanager", "iqkeyboardmanagerswift", "kingfisher", "leveldb", "lottie", "lottie-ios",
	"mbprogresshud", "nanopb", "onesignal", "onesignalcore", "onesignalextension", "onesignaloutcomes",
	"openssl", "openssl-grpc", "orderedset", "package_info", "package_info_plus", "path_provider",
	"path_provider_ios", "promises", "protobuf", "reachability", "realm", "realmswift", "rxcocoa", "rxrelay",
	"rxswift", "sdwebimage", "share_plus", "shared_preferences_ios", "snapkit", "sqflite", "starscream",
	"svprogresshud", "swiftygif", "swiftyjson", "toast", "unityframework", "url_launcher", "url_launcher_ios",
	"video_player_avfoundation", "wakelock", "webview_flutter_wkwebview",
	// Package names that differ from the framework name.
	"firebase-ios-sdk", "googlesignin-ios", "facebook-ios-sdk", "promises-objc", "gtm-session-fetcher",
	"google-utilities", "googledatatransport-ios", "nanopb-swift", "abseil-cpp-binary", "grpc-binary",
	"leveldb-library", "swift-protobuf", "realm-swift", "realm-core", "onesignal-xcframework")

var podLineRe = regexp.MustCompile(`^  - "?([A-Za-z0-9_\-+.]+)(/[^ "]*)?"? \(`)

// scanDependencies reads SwiftPM's Package.resolved and CocoaPods' Podfile.lock for SDKs on
// Apple's list. Those resolved through a package manager are noted as passed, since their
// current versions ship a manifest; the build tools check the rest at upload.
func (s *preflightScan) scanDependencies(path, rel string) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	add := func(name string) {
		key := strings.ToLower(name)
		if manifestSDKs[key] {
			if _, ok := s.sdks[name]; !ok {
				s.sdks[name] = rel
			}
		}
	}
	if filepath.Base(path) == "Package.resolved" {
		var pr struct {
			Pins   []struct{ Identity, Package string } `json:"pins"`
			Object struct {
				Pins []struct{ Package string } `json:"pins"`
			} `json:"object"`
		}
		if json.Unmarshal(raw, &pr) == nil {
			for _, p := range pr.Pins {
				add(firstNonEmpty(p.Identity, p.Package))
			}
			for _, p := range pr.Object.Pins {
				add(p.Package)
			}
		}
		return
	}
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "DEPENDENCIES:") {
			break
		}
		if m := podLineRe.FindStringSubmatch(line); m != nil {
			add(m[1])
		}
	}
}

// checkVendoredSDK looks inside a framework copied into the repo: if it's on Apple's list, it
// needs its own privacy manifest.
func (s *preflightScan) checkVendoredSDK(path string) {
	name := strings.TrimSuffix(strings.TrimSuffix(filepath.Base(path), ".xcframework"), ".framework")
	if !manifestSDKs[strings.ToLower(name)] {
		return
	}
	found := false
	filepath.WalkDir(path, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.Name() == "PrivacyInfo.xcprivacy" {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	if found {
		s.sdks[name] = s.rel(path)
	} else {
		s.unsignedSDKs = append(s.unsignedSDKs, s.rel(path))
	}
}

func (s *preflightScan) supportsIPhone() bool {
	if s.macOS && s.deviceFamily == "" {
		return false
	}
	return s.deviceFamily == "" || strings.Contains(s.deviceFamily, "1")
}

func (s *preflightScan) supportsIPad() bool { return strings.Contains(s.deviceFamily, "2") }

// checkSubmission covers what an upload or submission needs beyond the code's behavior.
func (s *preflightScan) checkSubmission(r *preflightReport, cfg *Config) {
	// UIWebView: uploads that use it are turned away.
	if at := s.signals["uiwebview"]; at != nil {
		r.problem("uiwebview", "ITMS-90809", at, "The app uses UIWebView. App Store Connect turns away builds that use it. Switch to WKWebView.")
	} else if s.sourceFiles > 0 {
		r.pass("uiwebview", "ITMS-90809", "No UIWebView.")
	}

	// The App Store icon.
	if s.hasProject && !s.macOS {
		switch {
		case s.iconComposer:
			r.pass("app-store-icon", "ITMS-90717", "The app icon is an Icon Composer file, which Xcode turns into every size it needs.")
		case s.icon.png == nil:
			r.warn("app-store-icon", "ITMS-90717", nil, "Found no AppIcon set in an asset catalog. Uploads need a 1024 by 1024 App Store icon.")
		case s.icon.width < 1024:
			at := spot{File: s.icon.rel}
			r.problem("app-store-icon", "ITMS-90717", &at, "The largest app icon is %d pixels wide. Uploads need a 1024 by 1024 App Store icon.", s.icon.width)
		case iconHasTransparency(s.icon.png):
			at := spot{File: s.icon.rel}
			r.problem("app-store-icon", "ITMS-90717", &at, "The App Store icon has transparent pixels. App Store Connect turns away icons with transparency, so flatten it onto a background.")
		default:
			r.pass("app-store-icon", "ITMS-90717", "The App Store icon is 1024 pixels and opaque (%s).", s.icon.rel)
		}
	}

	// Export compliance.
	if s.hasProject {
		if _, ok := s.infoKeys["ITSAppUsesNonExemptEncryption"]; ok {
			r.pass("export-compliance", "Export compliance", "ITSAppUsesNonExemptEncryption answers the encryption question at upload.")
		} else {
			r.warn("export-compliance", "Export compliance", nil, "No Info.plist sets ITSAppUsesNonExemptEncryption, so every build waits for an export compliance answer in App Store Connect. Set it to NO if the app only uses encryption built into Apple's platforms (HTTPS, Keychain), or YES and add your documentation.")
		}
	}

	// A privacy policy inside the app.
	if s.sourceFiles > 0 {
		if s.has("privacy-link") {
			r.pass("privacy-policy-in-app", "5.1.1(i)", "The app links to its privacy policy.")
		} else {
			r.warn("privacy-policy-in-app", "5.1.1(i)", nil, "Found no link to a privacy policy in the app. Apps must link to it inside the app, not only in the App Store listing.")
		}
	}

	// Privacy manifest contents.
	if s.manifestN > 0 {
		if s.manifestCollected {
			r.pass("privacy-manifest-collected-data", "Privacy manifest", "The privacy manifest lists the data the app collects (NSPrivacyCollectedDataTypes).")
		} else {
			r.warn("privacy-manifest-collected-data", "Privacy manifest", nil, "The privacy manifest has no NSPrivacyCollectedDataTypes. List what the app collects, or an empty list if it collects nothing, so the privacy report Xcode builds matches App Privacy.")
		}
		tracks := s.has("idfa") || s.has("ad-sdk")
		switch {
		case s.manifestTracking && !s.manifestDomains:
			r.warn("privacy-manifest-tracking", "Privacy manifest", nil, "The privacy manifest sets NSPrivacyTracking but lists no NSPrivacyTrackingDomains. iOS blocks tracking domains until people allow tracking, so list the ones the app uses.")
		case tracks && !s.manifestTracking:
			r.warn("privacy-manifest-tracking", "Privacy manifest", s.signals["idfa"], "The app uses the advertising identifier or an ad or attribution SDK, but its privacy manifest doesn't set NSPrivacyTracking. If it tracks, say so there and list the tracking domains.")
		}
	}

	// Third-party SDKs on Apple's privacy manifest list.
	sort.Strings(s.unsignedSDKs)
	for _, path := range s.unsignedSDKs {
		at := spot{File: path}
		r.problem("sdk-privacy-manifest", "ITMS-91061", &at, "This copy of an SDK on Apple's list has no privacy manifest. Uploads that include it are turned away. Update to a version that ships PrivacyInfo.xcprivacy, and is signed.")
	}
	if len(s.sdks) > 0 {
		names := sortedKeys(s.sdks)
		sort.Slice(names, func(i, j int) bool { return strings.ToLower(names[i]) < strings.ToLower(names[j]) })
		r.pass("sdk-privacy-manifest", "ITMS-91061", "SDKs on Apple's privacy manifest list come from a package manager or include a manifest: %s. Keep them on current versions, which ship one.", strings.Join(names, ", "))
	}

	// User-generated content.
	if at := s.signals["ugc"]; at != nil {
		if s.has("moderation") {
			r.pass("ugc-moderation", "1.2", "People can post content, and the app has ways to report or block.")
		} else {
			r.warn("ugc-moderation", "1.2", at, "People seem to be able to post or send content, but there's no sign of a way to report content or block users. Apps with user-generated content need filtering, reporting, blocking and published contact details.")
		}
	}

	// iPad.
	if s.supportsIPad() && !s.macOS {
		all := setOf(s.ipadOrientations...)
		full := all["UIInterfaceOrientationPortrait"] && all["UIInterfaceOrientationPortraitUpsideDown"] &&
			all["UIInterfaceOrientationLandscapeLeft"] && all["UIInterfaceOrientationLandscapeRight"]
		switch {
		case s.requiresFullScreen || full:
			r.pass("ipad-orientations", "iPad multitasking", "The iPad app supports every orientation, or asks for full screen.")
		case s.ipadOrientations != nil:
			r.warn("ipad-orientations", "iPad multitasking", nil, "The app runs on iPad but supports only %s there. iPad apps that multitask must support all four orientations; otherwise set UIRequiresFullScreen.", strings.Join(s.ipadOrientations, ", "))
		}
	}

}

// iconHasTransparency says whether any pixel of a PNG isn't fully opaque.
func iconHasTransparency(raw []byte) bool {
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return false
	}
	type opaquer interface{ Opaque() bool }
	if o, ok := img.(opaquer); ok {
		return !o.Opaque()
	}
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if _, _, _, a := img.At(x, y).RGBA(); a < 0xffff {
				return true
			}
		}
	}
	return false
}

// checkMetadataMore covers the listing in metadata/: screenshots for each device, review notes,
// demo account, Kids Category, trademarks, and whether the products it sells appear in the code.
func (s *preflightScan) checkMetadataMore(r *preflightReport, cfg Config) {
	root := cfg.MetadataPath()
	if _, err := os.Stat(root); err != nil {
		return
	}

	// Listing text: a pass when the text rules found nothing.
	textFindings := 0
	for _, f := range append(append([]preflightFinding{}, r.Problems...), r.Warnings...) {
		if strings.HasPrefix(f.Rule, "metadata-") {
			textFindings++
		}
	}

	// Trademarks and other apps' names in the name, subtitle and keywords.
	locales := listingLocales(root)
	trademark := false
	for _, loc := range locales {
		for _, file := range []string{"name.txt", "subtitle.txt", "keywords.txt"} {
			path := filepath.Join(root, loc, file)
			text, ok := readText(path)
			if !ok {
				continue
			}
			at := spot{File: filepath.ToSlash(cfg.Rel(path)), Line: 1}
			if m := appleTrademarkRe.FindString(text); m != "" {
				trademark = true
				r.warn("metadata-trademark", "5.2.1", &at, "Uses Apple's trademark %q. Apple's names don't belong in the app name, subtitle or keywords, apart from saying which devices the app runs on in the description.", m)
			} else if m := competitorRe.FindString(text); m != "" {
				trademark = true
				r.warn("metadata-trademark", "2.3.7", &at, "Mentions %q. Other apps' and brands' names in the name, subtitle or keywords read as gaming search, and App Review rejects them.", m)
			}
		}
	}
	if len(locales) > 0 && textFindings == 0 && !trademark {
		r.pass("metadata-text", "2.3", "The listing text in %d language(s) has no placeholders, beta wording, prices, other platforms or trademarks.", len(locales))
	}

	// Review notes and a demo account.
	notes, hasNotes := readText(filepath.Join(root, "review_information", "notes.txt"))
	login := s.has("login") || s.has("signup") || s.has("third-party-login") || s.has("apple-login")
	demoRe := regexp.MustCompile(`(?i)demo|test account|username|user name|password|sign[ -]?in|log[ -]?in|credentials`)
	switch {
	case !hasNotes || strings.TrimSpace(notes) == "":
		r.warn("review-notes", "2.3.1", nil, "%s/review_information/notes.txt is empty or missing. Tell App Review what's new in this version and how to reach it; generic notes get rejected.", cfg.MetadataDir)
	default:
		r.pass("review-notes", "2.3.1", "The repo has notes for App Review.")
	}
	if login {
		s.demoChecked = true
		if hasNotes && demoRe.MatchString(notes) {
			r.pass("demo-account", "2.1", "The app has a sign-in, and the review notes cover how to sign in.")
		} else {
			r.warn("demo-account", "2.1", s.signals["login"], "The app has a sign-in, but the review notes don't mention a demo account. Give App Review working credentials (in App Review Information) or a demo mode, and say so in the notes.")
		}
	}

	// Kids Category.
	if info := readAppInfo(root); info != nil {
		kids := false
		for _, c := range info.Categories {
			if strings.Contains(c, "KIDS") {
				kids = true
			}
		}
		if band, ok := info.AgeRating["kidsAgeBand"]; ok && band != nil && band != "" {
			kids = true
		}
		if kids {
			if at := firstSpot(s.signals["ad-sdk"], s.signals["analytics-sdk"], s.signals["idfa"]); at != nil {
				r.warn("kids-third-party", "1.3", at, "The app is in the Kids Category but includes third-party advertising or analytics. Kids Category apps shouldn't, except in the narrow cases the guideline allows.")
			} else {
				r.pass("kids-third-party", "1.3", "The Kids Category app has no third-party ads or analytics SDKs.")
			}
		}
	}

	// Screenshots for each device the app runs on, in the primary language (the others fall back to it).
	if !r.remoteChecked && cfg.Platform == "IOS" {
		media := loadMedia(cfg)
		if loc := primaryShotLocale(media, locales); loc != "" {
			types := media.Screenshots[loc]
			counts := map[string]int{}
			ipad := false
			for t, files := range types {
				counts[t] = len(files)
				if strings.HasPrefix(t, "APP_IPAD_") && len(files) > 0 {
					ipad = true
				}
			}
			iphone := hasIPhoneShots(counts)
			where := spot{File: filepath.ToSlash(cfg.Rel(filepath.Join(root, "screenshots", loc)))}
			if s.supportsIPhone() && iphone {
				if counts["APP_IPHONE_DUO"] > 0 {
					r.pass("iphone-duo-screenshots", "Screenshots", "There's an iPhone Duo screenshot set.")
				} else if problem, msg := iphoneDuoMessage(); problem {
					r.problem("iphone-duo-screenshots", "Screenshots", &where, "%s", msg)
				} else {
					r.warn("iphone-duo-screenshots", "Screenshots", &where, "%s", msg)
				}
			}
			if s.supportsIPad() {
				if ipad {
					r.pass("ipad-screenshots", "Screenshots", "The app runs on iPad and has iPad screenshots.")
				} else {
					r.warn("ipad-screenshots", "Screenshots", &where, "The app runs on iPad (TARGETED_DEVICE_FAMILY includes 2), but there are no iPad screenshots. App Store Connect needs a 13-inch iPad set.")
				}
			}
		}
	}

	// Products: what the listing sells should show up in the code, and the other way around.
	m := &LocalMetadata{Subscriptions: map[string]*localSubscription{}, InAppPurchases: map[string]*localSubscription{}}
	var unknown []string
	readProducts(filepath.Join(root, "subscriptions"), subscriptionLocFields, m.Subscriptions, &unknown)
	readProducts(filepath.Join(root, "in_app_purchases"), inAppPurchaseLocFields, m.InAppPurchases, &unknown)
	products := map[string]bool{}
	for id := range m.Subscriptions {
		products[id] = true
	}
	for id := range m.InAppPurchases {
		products[id] = true
	}
	if len(products) > 0 && s.sourceFiles > 0 {
		var missing []string
		for _, id := range sortedKeys(products) {
			if !s.literals[id] {
				missing = append(missing, id)
			}
		}
		var extra []string
		for _, id := range sortedKeys(s.purchaseIDs) {
			if !products[id] && strings.Count(id, ".") >= 2 {
				extra = append(extra, id)
			}
		}
		if len(missing) > 0 {
			r.warn("product-ids", "2.1", nil, "%s sells %s, but the code never names %s. If the app loads product IDs from a server, ignore this; otherwise App Review won't find them to test.",
				cfg.MetadataDir, strings.Join(missing, ", "), plural(len(missing), "it", "them"))
		}
		for _, id := range extra {
			at := s.purchaseIDs[id]
			r.warn("product-ids", "2.1", &at, "The code loads product %q, which isn't in %s/subscriptions or in_app_purchases. Check the ID matches App Store Connect, or the purchase won't load for App Review.", id, cfg.MetadataDir)
		}
		if len(missing) == 0 && len(extra) == 0 {
			r.pass("product-ids", "2.1", "Every product in the listing (%d) is named in the code.", len(products))
		}
	}
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func firstSpot(spots ...*spot) *spot {
	for _, s := range spots {
		if s != nil {
			return s
		}
	}
	return nil
}

// listingLocales lists the language folders in metadata/.
func listingLocales(root string) []string {
	var out []string
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		if e.IsDir() && !notLocaleDirs[e.Name()] && !strings.HasPrefix(e.Name(), ".") {
			out = append(out, e.Name())
		}
	}
	return out
}

// primaryShotLocale picks the language whose screenshots count: en-US if it has some, else the
// first language with screenshots.
func primaryShotLocale(media *LocalMedia, locales []string) string {
	if len(media.Screenshots["en-US"]) > 0 {
		return "en-US"
	}
	for _, loc := range sortedKeys(media.Screenshots) {
		if len(media.Screenshots[loc]) > 0 {
			return loc
		}
	}
	_ = locales
	return ""
}

var _ = fmt.Sprintf
