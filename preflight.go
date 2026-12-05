package main

import (
	"bufio"
	"bytes"
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// `appbird preflight` is a mock App Review of the app's own code. It reads the Xcode project in
// the repo (source files, Info.plist and build settings, entitlements, privacy manifests) and the
// repo's metadata text, and flags what commonly gets an app rejected. It never builds the app,
// never talks to App Store Connect, and never changes a file.
//
// Problems are rejections the scan is sure of, like a permission prompt with no usage string.
// Warnings are patterns App Review often rejects but that the code alone can't settle, like a
// sign-up screen with no way to delete the account. The guideline numbers are from Apple's App
// Review Guidelines: https://developer.apple.com/app-store/review/guidelines/

type preflightFinding struct {
	Rule      string     `json:"rule"` // what an ignore entry in appbird.json names
	Guideline *guideline `json:"guideline,omitempty"`
	File      string     `json:"file,omitempty"`
	Line      int        `json:"line,omitempty"`
	Message   string     `json:"message"`
	Severity  string     `json:"severity"` // "problem" or "warning"
	Ignored   string     `json:"ignored_because,omitempty"`
}

// Where is "file:line", or "" when the finding isn't about one place.
func (f preflightFinding) Where() string {
	if f.File == "" {
		return ""
	}
	return spot{f.File, f.Line}.String()
}

type preflightReport struct {
	Root              string `json:"root"`
	App               string `json:"app,omitempty"`      // bundle ID, when there's an appbird.json
	AppName           string `json:"app_name,omitempty"` // from metadata/ or Info.plist
	AppIcon           string `json:"app_icon,omitempty"` // the icon image the reports show
	iconPNG           []byte
	GeneratedAt       string             `json:"generated_at"`
	GuidelinesUpdated string             `json:"guidelines_updated"`
	SourceFiles       int                `json:"source_files"`
	InfoPlists        int                `json:"info_plists"`
	Manifests         int                `json:"privacy_manifests"`
	Binary            string             `json:"binary,omitempty"`   // the built app read with --binary
	Binaries          int                `json:"binaries,omitempty"` // Mach-O files read in it
	Problems          []preflightFinding `json:"problems"`
	Warnings          []preflightFinding `json:"warnings"`
	Passed            []preflightFinding `json:"passed"` // rules that ran and found nothing wrong
	Ignored           []preflightFinding `json:"ignored"`
	UnusedIgnores     []preflightIgnore  `json:"unused_ignores"`
	Reminders         []string           `json:"reminders"`
	Connect           *preflightConnect  `json:"app_store_connect,omitempty"`
	remoteChecked     bool               // screenshots came from App Store Connect
}

// spot is where a pattern first showed up.
type spot struct {
	File string
	Line int
}

func (s spot) String() string {
	if s.Line == 0 {
		return s.File
	}
	return fmt.Sprintf("%s:%d", s.File, s.Line)
}

func (r *preflightReport) problem(rule, guidelineID string, at *spot, format string, args ...any) {
	r.Problems = append(r.Problems, newPreflightFinding("problem", rule, guidelineID, at, format, args...))
}

func (r *preflightReport) warn(rule, guidelineID string, at *spot, format string, args ...any) {
	r.Warnings = append(r.Warnings, newPreflightFinding("warning", rule, guidelineID, at, format, args...))
}

// pass records a rule that ran and found the app in order.
func (r *preflightReport) pass(rule, guidelineID string, format string, args ...any) {
	r.Passed = append(r.Passed, newPreflightFinding("passed", rule, guidelineID, nil, format, args...))
}

func newPreflightFinding(severity, rule, guidelineID string, at *spot, format string, args ...any) preflightFinding {
	f := preflightFinding{Rule: rule, Severity: severity, Message: fmt.Sprintf(format, args...)}
	if g, ok := guidelineFor(guidelineID); ok {
		g.ID = guidelineID // keep the subsection, like 2.4.5(i)
		f.Guideline = &g
	}
	if at != nil {
		f.File, f.Line = at.File, at.Line
	}
	return f
}

// Folders that hold other people's code or build output.
var preflightSkipDirs = setOf(".git", ".build", ".swiftpm", "Pods", "Carthage", "DerivedData", "build",
	"node_modules", "SourcePackages", "vendor", "fastlane", ".github")

var sourceExts = setOf(".swift", ".m", ".mm", ".h", ".c", ".cc", ".cpp")

// A signal is a code pattern. The scan records where each one first shows up in the app's
// own (non-test) source.
type signal struct {
	name string
	re   *regexp.Regexp
	// debugOK: ignore it inside #if DEBUG, where it never reaches App Review.
	debugOK bool
}

func sig(name, pattern string) signal { return signal{name: name, re: regexp.MustCompile(pattern)} }

var preflightSignals = []signal{
	// Permission prompts (5.1.1). Each needs its usage string, or the app crashes when it asks.
	sig("camera", `AVCaptureSession|AVCaptureDevice\b|sourceType\s*=\s*\.camera\b|UIImagePickerControllerSourceTypeCamera|DataScannerViewController|VNDocumentCameraViewController`),
	sig("microphone", `AVAudioRecorder|requestRecordPermission|\.inputNode\b|AVCaptureDevice\.requestAccess\(for:\s*\.audio|AVMediaTypeAudio`),
	sig("photos", `PHPhotoLibrary\.(requestAuthorization|authorizationStatus)|PHAsset\.fetch|PHAssetCollection\.fetch`),
	sig("photos-add", `UIImageWriteToSavedPhotosAlbum|UISaveVideoAtPathToSavedPhotosAlbum|PHPhotoLibrary\.shared\(\)\.performChanges|PHAssetChangeRequest|\.addOnly\b`),
	sig("location", `requestWhenInUseAuthorization|CLLocationUpdate\.liveUpdates|CLServiceSession|startUpdatingLocation|requestLocation\(\)`),
	sig("location-always", `requestAlwaysAuthorization`),
	sig("contacts", `CNContactStore`),
	sig("calendar", `requestFullAccessToEvents|requestAccess\(to:\s*\.event|EKEntityTypeEvent|requestWriteOnlyAccessToEvents`),
	sig("reminders", `requestFullAccessToReminders|requestAccess\(to:\s*\.reminder|EKEntityTypeReminder`),
	sig("health", `HKHealthStore`),
	sig("tracking", `ATTrackingManager`),
	sig("bluetooth", `CBCentralManager|CBPeripheralManager`),
	sig("speech", `SFSpeechRecognizer`),
	sig("faceid", `LAContext`),
	sig("motion", `CMMotionActivityManager|CMPedometer|CMAltimeter|CMMotionActivity\b`),
	sig("nfc", `NFCNDEFReaderSession|NFCTagReaderSession|NFCVASReaderSession`),
	sig("music", `MPMediaLibrary|MPMediaQuery|MusicAuthorization`),
	sig("localnetwork", `NWBrowser|NetServiceBrowser|NWListener|DNSServiceBrowse`),
	sig("homekit", `HMHomeManager`),
	sig("siri", `requestSiriAuthorization`),

	// Required reason APIs, which need a reason in a privacy manifest (ITMS-91053).
	sig("api-userdefaults", `\bUserDefaults\b|NSUserDefaults|@AppStorage|@SceneStorage`),
	sig("api-filetimestamp", `\.(creationDate|contentModificationDate|contentAccessDate|attributeModificationDate)Key\b|FileAttributeKey\.(creationDate|modificationDate)|\[\s*\.(creationDate|modificationDate)\s*\]|NSFile(Creation|Modification)Date|\.file(Creation|Modification)Date\(\)|getattrlist|(^|[^.\w])(f|l)?stat(at)?\(`),
	sig("api-boottime", `systemUptime|mach_absolute_time`),
	sig("api-diskspace", `volumeAvailableCapacity|volumeTotalCapacity|systemFreeSize|\.systemSize\b|(^|[^.\w])f?statv?fs\(`),
	sig("api-keyboards", `activeInputModes`),

	// Accounts and sign-in.
	sig("signup", `(?i)createUser\(|createAccount|signUp\(|"sign ?up"|"create (an |your )?account"|"register"|registerUser`),
	sig("delete-account", `(?i)delete ?(my |your |the )?account|deleteUser|deleteAccount|remove ?account|close ?(my |your )?account|currentUser\??\.delete\(|user\.delete\(|revokeToken|revoke\(`),
	sig("third-party-login", `GoogleSignIn|GIDSignIn|FBSDKLoginKit|FacebookLogin|LoginManager\(\)\.logIn|TwitterKit|LineSDK|KakaoSDKAuth|LoginWithAmazon|MSALPublicClientApplication`),
	sig("apple-login", `ASAuthorizationAppleIDProvider|SignInWithAppleButton|ASAuthorizationAppleIDButton|OAuthProvider\.appleCredential`),
	sig("login", `SecureField|isSecureTextEntry|secureTextEntry|signIn\(with|signIn\(email|login\(email|ASAuthorizationPasswordProvider`),

	// Tracking and data sharing.
	sig("idfa", `ASIdentifierManager|advertisingIdentifier`),
	sig("ad-sdk", `import (GoogleMobileAds|FBAudienceNetwork|AppLovinSDK|UnityAds|IronSource|AdjustSdk|Adjust|AppsFlyerLib|Branch|Kochava|Singular)\b`),
	sig("third-party-ai", `api\.openai\.com|api\.anthropic\.com|generativelanguage\.googleapis\.com|api\.mistral\.ai|api\.groq\.com|openrouter\.ai|api\.perplexity\.ai|api\.x\.ai|api\.deepseek\.com|import (OpenAI|OpenAIKit|SwiftOpenAI|Anthropic|SwiftAnthropic|GoogleGenerativeAI|FirebaseVertexAI|FirebaseAI)\b`),

	// Payments.
	sig("iap-purchase", `\bproduct\.purchase\(|\.purchase\(\s*(product|options)|SKPaymentQueue\.default\(\)\.add\(|addPayment:|Purchases\.shared\.purchase|purchase\(package|SubscriptionStoreView|\bStoreView\(|\bProductView\(`),
	sig("iap-restore", `AppStore\.sync|restoreCompletedTransactions|restorePurchases|RestorePurchases|restoreTransactions`),
	sig("subscription", `SubscriptionStoreView|\.autoRenewable\b|Product\.SubscriptionInfo|subscriptionPeriod|SKProductSubscriptionPeriod|subscriptionStatus`),
	sig("terms-link", `(?i)terms of (use|service)|termsOfUse|termsOfService|stdeula|/terms|\beula\b|\.policies\b|subscriptionStorePolicyDestination`),
	sig("privacy-link", `(?i)privacy ?policy|/privacy|\.policies\b|subscriptionStorePolicyDestination`),
	sig("external-payments", `import (Stripe|StripePaymentSheet|StripeApplePay|Braintree\w*|PayPalCheckout|PayPal\w*|SquareInAppPaymentsSDK|Adyen\w*)\b`),

	// Private APIs and downloaded code (2.5.1, 2.5.2).
	sig("private-api", `UIGetScreenImage|LSApplicationWorkspace|_UIApplication|PrivateFrameworks|value\(forKey:\s*"_|setValue\(.*forKey:\s*"_|valueForKey:@"_|setValue:.*forKey:@"_|NSSelectorFromString\(\s*@?"_|@selector\(_`),
	sig("hot-patch", `JSPatch|JPEngine|import Rollout\b|Rollout\.io|\bdlopen\(`),

	// Leftovers that break in App Review's hands (2.1).
	{name: "placeholder", re: regexp.MustCompile(`(?i)lorem ipsum`), debugOK: true},
	{name: "local-server", re: regexp.MustCompile(`"https?://(localhost|127\.0\.0\.1|0\.0\.0\.0|192\.168\.\d+\.\d+|10\.\d+\.\d+\.\d+)`), debugOK: true},

	// What background modes need (2.5.4).
	sig("audio-playback", `AVAudioPlayer|AVPlayer|AVAudioEngine|AVAudioSession|AVQueuePlayer|MPNowPlayingInfoCenter`),
	sig("location-manager", `CLLocationManager|CLLocationUpdate|CLBackgroundActivitySession`),
	sig("voip", `PKPushRegistry|CXProvider|CallKit`),
	sig("accessory", `EAAccessory`),
	sig("webview", `WKWebView|UIWebView|WebView\(`),

	// Newer checks.
	sig("uiwebview", `\bUIWebView\b`),
	sig("ugc", `(?i)\b(createPost|uploadPost|publishPost|submitPost|postComment|addComment|submitComment|createComment|ChatView|ChatRoom|MessageComposer|ComposePost|NewPostView|CommentsView)\b`),
	sig("moderation", `(?i)(report(User|Content|Post|Comment|Abuse|Message)|blockUser|"report( (this|post|user|comment|abuse))?"|"block( (this )?user)?"|flag(Content|Post|Comment)|muteUser)`),
	sig("analytics-sdk", `import (FirebaseAnalytics|Mixpanel|Amplitude|AmplitudeSwift|Segment|PostHog|Flurry_iOS_SDK|AppCenterAnalytics|Heap|Countly|AppsFlyerLib|AdjustSdk|Branch)\b`),
}

// permission ties a prompt to the Info.plist keys that satisfy it. Any one key in a group does.
type permission struct {
	signal string
	what   string
	keys   []string
}

var preflightPermissions = []permission{
	{"camera", "the camera", []string{"NSCameraUsageDescription"}},
	{"microphone", "the microphone", []string{"NSMicrophoneUsageDescription"}},
	{"photos", "the photo library", []string{"NSPhotoLibraryUsageDescription"}},
	{"photos-add", "saving to the photo library", []string{"NSPhotoLibraryAddUsageDescription", "NSPhotoLibraryUsageDescription"}},
	{"location", "location", []string{"NSLocationWhenInUseUsageDescription"}},
	{"location-always", "location in the background", []string{"NSLocationAlwaysAndWhenInUseUsageDescription"}},
	{"contacts", "contacts", []string{"NSContactsUsageDescription"}},
	{"calendar", "calendars", []string{"NSCalendarsFullAccessUsageDescription", "NSCalendarsWriteOnlyAccessUsageDescription", "NSCalendarsUsageDescription"}},
	{"reminders", "reminders", []string{"NSRemindersFullAccessUsageDescription", "NSRemindersUsageDescription"}},
	{"health", "Health data", []string{"NSHealthShareUsageDescription"}},
	{"tracking", "tracking (App Tracking Transparency)", []string{"NSUserTrackingUsageDescription"}},
	{"bluetooth", "Bluetooth", []string{"NSBluetoothAlwaysUsageDescription"}},
	{"speech", "speech recognition", []string{"NSSpeechRecognitionUsageDescription"}},
	{"faceid", "Face ID", []string{"NSFaceIDUsageDescription"}},
	{"motion", "motion and fitness data", []string{"NSMotionUsageDescription"}},
	{"nfc", "NFC", []string{"NFCReaderUsageDescription"}},
	{"music", "the music library", []string{"NSAppleMusicUsageDescription"}},
	{"localnetwork", "the local network", []string{"NSLocalNetworkUsageDescription"}},
	{"homekit", "HomeKit", []string{"NSHomeKitUsageDescription"}},
	{"siri", "Siri", []string{"NSSiriUsageDescription"}},
}

var requiredReasonAPIs = []struct{ signal, category, what string }{
	{"api-userdefaults", "NSPrivacyAccessedAPICategoryUserDefaults", "UserDefaults"},
	{"api-filetimestamp", "NSPrivacyAccessedAPICategoryFileTimestamp", "file timestamps"},
	{"api-boottime", "NSPrivacyAccessedAPICategorySystemBootTime", "system boot time"},
	{"api-diskspace", "NSPrivacyAccessedAPICategoryDiskSpace", "disk space"},
	{"api-keyboards", "NSPrivacyAccessedAPICategoryActiveKeyboards", "active keyboards"},
}

// backgroundModes ties a UIBackgroundModes entry to code that uses it.
var backgroundModes = map[string]string{
	"audio":                "audio-playback",
	"location":             "location-manager",
	"voip":                 "voip",
	"bluetooth-central":    "bluetooth",
	"bluetooth-peripheral": "bluetooth",
	"external-accessory":   "accessory",
}

// preflightScan is everything the walk collected.
type preflightScan struct {
	root        string
	signals     map[string]*spot
	sourceFiles int
	infoKeys    map[string]string // Info.plist key -> value (strings), from plists and INFOPLIST_KEY_ build settings
	infoWhere   map[string]spot
	bgModes     []string
	arbitrary   *spot           // NSAllowsArbitraryLoads = true
	manifests   map[string]bool // privacy manifest categories with a reason
	manifestN   int
	infoPlists  int
	macOS       bool // a Mac target was found
	sandboxed   bool
	ui          []spot // placeholder text in storyboards and xibs
	icon        appIcon

	// What the newer checks read.
	hasProject         bool              // an Xcode project or Info.plist was found
	literals           map[string]bool   // string literals in the app's source
	purchaseIDs        map[string]spot   // string literals on lines that load or buy products
	deviceFamily       string            // TARGETED_DEVICE_FAMILY: "1" iPhone, "2" iPad, "1,2" both
	ipadOrientations   []string          // UISupportedInterfaceOrientations~ipad
	requiresFullScreen bool              // UIRequiresFullScreen
	manifestCollected  bool              // a privacy manifest has NSPrivacyCollectedDataTypes
	manifestTracking   bool              // a privacy manifest has NSPrivacyTracking = true
	manifestDomains    bool              // a privacy manifest lists NSPrivacyTrackingDomains
	sdks               map[string]string // SDKs on Apple's privacy manifest list -> where found
	unsignedSDKs       []string          // vendored binaries on that list without a privacy manifest
	demoChecked        bool              // the review notes were checked for a demo account
	iconComposer       bool              // an Icon Composer .icon file (Xcode 26) is the app icon
}

// remote says App Store Connect's screenshots are checked elsewhere (by check), so the
// offline screenshot rules stand down.
func runPreflight(root string, cfg *Config, remote bool) (*preflightReport, error) {
	s := &preflightScan{root: root, signals: map[string]*spot{}, infoKeys: map[string]string{},
		infoWhere: map[string]spot{}, manifests: map[string]bool{}, literals: map[string]bool{},
		purchaseIDs: map[string]spot{}, sdks: map[string]string{}}
	if err := s.walk(); err != nil {
		return nil, err
	}
	if cfg != nil && cfg.Platform == "MAC_OS" {
		s.macOS = true
	}
	r := &preflightReport{Root: root, SourceFiles: s.sourceFiles, InfoPlists: s.infoPlists, Manifests: s.manifestN, remoteChecked: remote}
	r.AppName = s.appName(cfg)
	if s.icon.png != nil {
		r.AppIcon = s.icon.rel
		r.iconPNG = s.icon.png
	}
	if s.sourceFiles == 0 && s.infoPlists == 0 {
		r.warn("no-source", "", nil, "Found no Swift or Objective-C source and no Info.plist under %s. Run preflight from the app's repo, or pass its path.", root)
	}
	s.checkPermissions(r)
	s.checkPrivacyManifest(r)
	s.checkAccounts(r)
	s.checkTracking(r)
	s.checkPayments(r)
	s.checkCode(r)
	s.checkPlatform(r)
	s.checkSubmission(r, cfg)
	if cfg != nil {
		checkMetadataText(r, *cfg)
		s.checkMetadataMore(r, *cfg)
	}
	r.Reminders = s.reminders()
	return r, nil
}

func (s *preflightScan) has(name string) bool { return s.signals[name] != nil }

func (s *preflightScan) rel(path string) string {
	if r, err := filepath.Rel(s.root, path); err == nil {
		return filepath.ToSlash(r)
	}
	return path
}

func isTestPath(rel string) bool {
	for _, part := range strings.Split(rel, "/") {
		if strings.HasSuffix(part, "Tests") || strings.HasSuffix(part, "Test") || part == "Preview Content" {
			return true
		}
	}
	return false
}

func (s *preflightScan) walk() error {
	return filepath.WalkDir(s.root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil // unreadable: skip it
		}
		name := d.Name()
		if d.IsDir() {
			if strings.HasSuffix(name, ".xcassets") && !isTestPath(s.rel(path)) {
				s.findIcon(path)
			}
			if strings.HasSuffix(name, ".icon") {
				if _, err := os.Stat(filepath.Join(path, "icon.json")); err == nil {
					s.iconComposer = true
				}
			}
			if strings.HasSuffix(name, ".xcframework") || strings.HasSuffix(name, ".framework") {
				s.checkVendoredSDK(path)
			}
			if name == "Carthage" {
				matches, _ := filepath.Glob(filepath.Join(path, "Build", "*.xcframework"))
				for _, m := range matches {
					s.checkVendoredSDK(m)
				}
			}
			if path != s.root && (preflightSkipDirs[name] || strings.HasSuffix(name, ".xcassets") ||
				strings.HasSuffix(name, ".framework") || strings.HasSuffix(name, ".xcframework") || strings.HasPrefix(name, ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		rel := s.rel(path)
		if isTestPath(rel) {
			return nil
		}
		if info, err := d.Info(); err != nil || info.Size() > 4<<20 {
			return nil
		}
		ext := filepath.Ext(name)
		switch {
		case sourceExts[ext]:
			s.sourceFiles++
			return s.scanSource(path, rel)
		case name == "project.pbxproj":
			s.hasProject = true
			return s.scanPbxproj(path, rel)
		case name == "Package.resolved" || name == "Podfile.lock":
			s.scanDependencies(path, rel)
			return nil
		case name == "PrivacyInfo.xcprivacy":
			return s.scanManifest(path)
		case ext == ".entitlements":
			return s.scanEntitlements(path)
		case ext == ".plist" && (name == "Info.plist" || strings.HasSuffix(name, "-Info.plist")):
			return s.scanInfoPlist(path, rel)
		case ext == ".storyboard" || ext == ".xib":
			return s.scanUI(path, rel)
		}
		return nil
	})
}

func (s *preflightScan) scanSource(path, rel string) error {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	var ifs []bool // #if stack: true while inside a DEBUG branch
	inComment := false
	for n := 1; sc.Scan(); n++ {
		line := sc.Text()
		trim := strings.TrimSpace(line)
		if inComment {
			if i := strings.Index(trim, "*/"); i >= 0 {
				inComment = false
				trim = strings.TrimSpace(trim[i+2:])
			} else {
				continue
			}
		}
		if strings.HasPrefix(trim, "/*") && !strings.Contains(trim, "*/") {
			inComment = true
			continue
		}
		if strings.HasPrefix(trim, "//") || strings.HasPrefix(trim, "*") {
			continue
		}
		switch {
		case strings.HasPrefix(trim, "#if"):
			ifs = append(ifs, strings.Contains(trim, "DEBUG") && !strings.Contains(trim, "!DEBUG"))
		case strings.HasPrefix(trim, "#else") && len(ifs) > 0:
			ifs[len(ifs)-1] = !ifs[len(ifs)-1]
		case strings.HasPrefix(trim, "#endif") && len(ifs) > 0:
			ifs = ifs[:len(ifs)-1]
		}
		debug := false
		for _, d := range ifs {
			debug = debug || d
		}
		s.collectLiterals(trim, rel, n)
		for _, sg := range preflightSignals {
			if s.signals[sg.name] != nil || (debug && sg.debugOK) {
				continue
			}
			if sg.re.MatchString(trim) {
				s.signals[sg.name] = &spot{rel, n}
			}
		}
	}
	return nil
}

var (
	infoPlistKeyRe = regexp.MustCompile(`^\s*INFOPLIST_KEY_(\w+)\s*=\s*(.*?);\s*$`)
	sdkRootMacRe   = regexp.MustCompile(`SDKROOT\s*=\s*macosx|SUPPORTED_PLATFORMS\s*=\s*"?[^;]*macosx|SUPPORTS_MACCATALYST\s*=\s*YES`)
	sandboxYesRe   = regexp.MustCompile(`ENABLE_APP_SANDBOX\s*=\s*YES`)
	deviceFamilyRe = regexp.MustCompile(`TARGETED_DEVICE_FAMILY\s*=\s*"?([0-9,]+)"?;`)
)

// scanPbxproj reads Info.plist keys that Xcode generates from build settings (INFOPLIST_KEY_*),
// and whether a target builds for the Mac.
func (s *preflightScan) scanPbxproj(path, rel string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	for i, line := range strings.Split(string(raw), "\n") {
		if m := infoPlistKeyRe.FindStringSubmatch(line); m != nil {
			v := strings.Trim(m[2], `"`)
			if _, ok := s.infoKeys[m[1]]; !ok || s.infoKeys[m[1]] == "" {
				s.infoKeys[m[1]] = v
				s.infoWhere[m[1]] = spot{rel, i + 1}
			}
		}
	}
	if m := deviceFamilyRe.FindSubmatch(raw); m != nil && s.deviceFamily == "" {
		s.deviceFamily = string(m[1])
	}
	if v := s.infoKeys["UISupportedInterfaceOrientations_iPad"]; v != "" && s.ipadOrientations == nil {
		s.ipadOrientations = strings.Fields(v)
	}
	if v := s.infoKeys["UIRequiresFullScreen"]; v == "YES" {
		s.requiresFullScreen = true
	}
	if sdkRootMacRe.Match(raw) {
		s.macOS = true
	}
	if sandboxYesRe.Match(raw) {
		s.sandboxed = true
	}
	return nil
}

func (s *preflightScan) scanInfoPlist(path, rel string) error {
	v, err := readPlist(path)
	if err != nil {
		return nil
	}
	dict, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	s.infoPlists++
	s.hasProject = true
	for k, val := range dict {
		str, _ := val.(string)
		if old, ok := s.infoKeys[k]; !ok || old == "" {
			s.infoKeys[k] = str
			s.infoWhere[k] = spot{File: rel}
		}
	}
	if modes, ok := dict["UIBackgroundModes"].([]any); ok {
		for _, m := range modes {
			if str, ok := m.(string); ok {
				s.bgModes = append(s.bgModes, str)
			}
		}
	}
	if ats, ok := dict["NSAppTransportSecurity"].(map[string]any); ok && ats["NSAllowsArbitraryLoads"] == true {
		s.arbitrary = &spot{File: rel}
	}
	if _, ok := dict["LSMinimumSystemVersion"]; ok {
		s.macOS = true
	}
	if list, ok := dict["UISupportedInterfaceOrientations~ipad"].([]any); ok && s.ipadOrientations == nil {
		s.ipadOrientations = []string{}
		for _, o := range list {
			if str, ok := o.(string); ok {
				s.ipadOrientations = append(s.ipadOrientations, str)
			}
		}
	}
	if dict["UIRequiresFullScreen"] == true {
		s.requiresFullScreen = true
	}
	return nil
}

func (s *preflightScan) scanManifest(path string) error {
	v, err := readPlist(path)
	if err != nil {
		return nil
	}
	s.manifestN++
	dict, _ := v.(map[string]any)
	types, _ := dict["NSPrivacyAccessedAPITypes"].([]any)
	for _, t := range types {
		entry, _ := t.(map[string]any)
		cat, _ := entry["NSPrivacyAccessedAPIType"].(string)
		reasons, _ := entry["NSPrivacyAccessedAPITypeReasons"].([]any)
		if cat != "" && len(reasons) > 0 {
			s.manifests[cat] = true
		}
	}
	if _, ok := dict["NSPrivacyCollectedDataTypes"]; ok {
		s.manifestCollected = true
	}
	if dict["NSPrivacyTracking"] == true {
		s.manifestTracking = true
	}
	if domains, ok := dict["NSPrivacyTrackingDomains"].([]any); ok && len(domains) > 0 {
		s.manifestDomains = true
	}
	return nil
}

func (s *preflightScan) scanEntitlements(path string) error {
	v, err := readPlist(path)
	if err != nil {
		return nil
	}
	if dict, ok := v.(map[string]any); ok && dict["com.apple.security.app-sandbox"] == true {
		s.sandboxed = true
	}
	return nil
}

func (s *preflightScan) scanUI(path, rel string) error {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	re := regexp.MustCompile(`(?i)lorem ipsum`)
	for n := 1; sc.Scan(); n++ {
		if re.MatchString(sc.Text()) {
			s.ui = append(s.ui, spot{rel, n})
			return nil
		}
	}
	return nil
}

// Vague usage strings App Review sends back: they don't say what the app does with the data.
var vagueUsageRe = regexp.MustCompile(`(?i)^\s*(this app )?(needs|requires|wants|uses) (access to )?(your |the )?\w+( access)?\.?\s*$`)

func (s *preflightScan) checkPermissions(r *preflightReport) {
	for _, p := range preflightPermissions {
		at := s.signals[p.signal]
		if at == nil {
			continue
		}
		var key, val string
		for _, k := range p.keys {
			if v, ok := s.infoKeys[k]; ok {
				key, val = k, v
				break
			}
		}
		switch {
		case key == "":
			r.problem("usage-string."+p.signal, "5.1.1", at, "The app asks for %s, but no Info.plist has %s. The app crashes when it asks, and App Review rejects it.", p.what, p.keys[0])
		case strings.TrimSpace(val) == "":
			w := s.infoWhere[key]
			r.problem("usage-string."+p.signal, "5.1.1", &w, "%s is empty. Say what the app does with %s.", key, p.what)
		case len(strings.Fields(val)) < 4 || vagueUsageRe.MatchString(val):
			w := s.infoWhere[key]
			r.warn("vague-usage-string."+p.signal, "5.1.1", &w, "%s (%q) is too vague. App Review wants to know what the app does with %s, with an example.", key, val, p.what)
		default:
			r.pass("usage-string."+p.signal, "5.1.1", "The app asks for %s, and %s says why.", p.what, key)
		}
	}
	if s.has("location-always") && !s.has("location") {
		if _, ok := s.infoKeys["NSLocationWhenInUseUsageDescription"]; !ok {
			r.problem("usage-string.location", "5.1.1", s.signals["location-always"], "Asking for location in the background also needs NSLocationWhenInUseUsageDescription.")
		}
	}
}

func (s *preflightScan) checkPrivacyManifest(r *preflightReport) {
	for _, api := range requiredReasonAPIs {
		at := s.signals[api.signal]
		if at == nil {
			continue
		}
		if s.manifests[api.category] {
			r.pass("privacy-manifest."+strings.TrimPrefix(api.category, "NSPrivacyAccessedAPICategory"), "ITMS-91053",
				"The app uses %s, and its privacy manifest gives a reason.", api.what)
			continue
		}
		rule := "privacy-manifest." + strings.TrimPrefix(api.category, "NSPrivacyAccessedAPICategory")
		if s.manifestN == 0 {
			r.problem(rule, "ITMS-91053", at, "The app uses %s, which needs a stated reason, but there's no PrivacyInfo.xcprivacy. Add one with %s and a reason. Without it App Store Connect turns the build away.", api.what, api.category)
		} else {
			r.problem(rule, "ITMS-91053", at, "The app uses %s, but PrivacyInfo.xcprivacy gives no reason for %s. Without one App Store Connect turns the build away.", api.what, api.category)
		}
	}
}

func (s *preflightScan) checkAccounts(r *preflightReport) {
	if s.has("signup") && s.has("delete-account") {
		r.pass("account-deletion", "5.1.1(v)", "People can create an account, and the app has a way to delete it.")
	}
	if s.has("third-party-login") && s.has("apple-login") {
		r.pass("sign-in-with-apple", "4.8", "Sign in with Apple is offered next to the third-party sign-in.")
	}
	if s.has("signup") && !s.has("delete-account") {
		r.warn("account-deletion", "5.1.1(v)", s.signals["signup"], "The app seems to let people create an account, but there's no sign of a way to delete it. Apps that create accounts must let people delete them from inside the app.")
	}
	if s.has("third-party-login") && !s.has("apple-login") {
		r.warn("sign-in-with-apple", "4.8", s.signals["third-party-login"], "The app offers a third-party sign-in but not Sign in with Apple. Offer Sign in with Apple, or another sign-in that limits data to name and email, lets people hide their email, and doesn't track them.")
	}
}

func (s *preflightScan) checkTracking(r *preflightReport) {
	if (s.has("idfa") || s.has("ad-sdk")) && s.has("tracking") {
		r.pass("tracking-idfa", "5.1.2", "The app asks with App Tracking Transparency before tracking.")
	}
	if at := s.signals["idfa"]; at != nil && !s.has("tracking") {
		r.warn("tracking-idfa", "5.1.2", at, "The app reads the advertising identifier but never asks with App Tracking Transparency. Without permission it's all zeros, and App Review rejects tracking without the prompt.")
	} else if at := s.signals["ad-sdk"]; at != nil && !s.has("tracking") {
		r.warn("tracking-sdk", "5.1.2", at, "The app includes an ad or attribution SDK but never asks with App Tracking Transparency. If the SDK tracks people across apps, ask first, and say so in App Privacy.")
	}
	if at := s.signals["third-party-ai"]; at != nil {
		r.warn("third-party-ai", "5.1.2(i)", at, "The app sends data to a third-party AI service. If any of it is personal data, say so clearly in the app and get explicit permission before sending it.")
	}
}

func (s *preflightScan) checkPayments(r *preflightReport) {
	if s.has("iap-purchase") && s.has("iap-restore") {
		r.pass("restore-purchases", "3.1.1", "The app sells in-app purchases and has a way to restore them.")
	}
	if s.has("subscription") && s.has("terms-link") && s.has("privacy-link") {
		r.pass("subscription-links", "3.1.2", "The subscription screens link to the Terms of Use and the privacy policy.")
	}
	if at := s.signals["iap-purchase"]; at != nil && !s.has("iap-restore") {
		r.warn("restore-purchases", "3.1.1", at, "The app sells in-app purchases but has no Restore Purchases (AppStore.sync() or restoreCompletedTransactions). App Review rejects apps without a way to restore.")
	}
	if at := s.signals["subscription"]; at != nil {
		var need []string
		if !s.has("terms-link") {
			need = append(need, "Terms of Use (EULA)")
		}
		if !s.has("privacy-link") {
			need = append(need, "privacy policy")
		}
		if len(need) > 0 {
			r.warn("subscription-links", "3.1.2", at, "The app sells subscriptions but shows no link to its %s. Subscription screens need both, along with price and length.", strings.Join(need, " or "))
		}
	}
	if at := s.signals["external-payments"]; at != nil {
		r.warn("external-payments", "3.1.1", at, "The app includes a third-party payment SDK. That's fine for physical goods and services used outside the app. Digital content and features must use in-app purchase (outside the US storefront rules for external links).")
	}
}

func (s *preflightScan) checkCode(r *preflightReport) {
	if at := s.signals["private-api"]; at != nil {
		r.warn("private-api", "2.5.1", at, "This looks like a private API or a private property reached by key. Apps may only use public APIs.")
	}
	if at := s.signals["hot-patch"]; at != nil {
		r.warn("downloaded-code", "2.5.2", at, "This looks like loading or patching code at runtime. Apps can't download or run code that changes their features.")
	}
	if at := s.signals["placeholder"]; at != nil {
		r.warn("placeholder", "2.1", at, "Lorem ipsum in the app. App Review rejects apps with placeholder content.")
	}
	for _, at := range s.ui {
		r.warn("placeholder", "2.1", &at, "Lorem ipsum in a storyboard or xib. Make sure it's replaced before anyone sees it.")
	}
	if at := s.signals["local-server"]; at != nil {
		r.warn("local-server", "2.1", at, "The app talks to a local or private address outside #if DEBUG. App Review can't reach it, so the feature will look broken.")
	}
	sort.Strings(s.bgModes)
	for _, mode := range s.bgModes {
		if need, ok := backgroundModes[mode]; ok && !s.has(need) {
			w := s.infoWhere["UIBackgroundModes"]
			r.warn("background-mode."+mode, "2.5.4", &w, "UIBackgroundModes has %q, but the code doesn't seem to use it. Declare only the background modes the app uses.", mode)
		}
	}
	if s.arbitrary != nil {
		r.warn("arbitrary-loads", "ATS", s.arbitrary, "NSAllowsArbitraryLoads is on, which allows plain HTTP everywhere. Prefer exceptions for the domains that need it. App Review may ask why.")
	}
	if at := s.signals["webview"]; at != nil && s.sourceFiles <= 3 {
		r.warn("web-wrapper", "4.2", at, "The app is mostly a web view. App Review rejects apps that are a website in a wrapper. Add features that feel like an app.")
	}
	if s.sourceFiles == 0 {
		return
	}
	if !s.has("private-api") {
		r.pass("private-api", "2.5.1", "No private API use found in %d source file(s).", s.sourceFiles)
	}
	if !s.has("hot-patch") {
		r.pass("downloaded-code", "2.5.2", "No runtime code loading or patching found.")
	}
	if !s.has("placeholder") && len(s.ui) == 0 {
		r.pass("placeholder", "2.1", "No placeholder text in the app.")
	}
	if !s.has("local-server") {
		r.pass("local-server", "2.1", "No local or private server addresses outside #if DEBUG.")
	}
	if len(s.bgModes) > 0 {
		unused := false
		for _, mode := range s.bgModes {
			if need, ok := backgroundModes[mode]; ok && !s.has(need) {
				unused = true
			}
		}
		if !unused {
			r.pass("background-mode", "2.5.4", "Every declared background mode is used (%s).", strings.Join(s.bgModes, ", "))
		}
	}
	if s.infoPlists > 0 && s.arbitrary == nil {
		r.pass("arbitrary-loads", "ATS", "App Transport Security is on: NSAllowsArbitraryLoads isn't set.")
	}
}

func (s *preflightScan) checkPlatform(r *preflightReport) {
	if s.macOS && s.sandboxed {
		r.pass("mac-sandbox", "2.4.5(i)", "The Mac app turns on App Sandbox.")
	}
	if s.macOS && !s.sandboxed {
		r.problem("mac-sandbox", "2.4.5(i)", nil, "This looks like a Mac app, but no entitlements file turns on App Sandbox (com.apple.security.app-sandbox) and ENABLE_APP_SANDBOX isn't set. Mac App Store apps must be sandboxed.")
	}
}

func (s *preflightScan) reminders() []string {
	out := []string{
		"Run the release build on a real device and try every screen. Crashes and broken links are the most common rejection (2.1).",
		"Make the App Privacy answers in App Store Connect match what the app and its SDKs collect (5.1.1, 5.1.2).",
	}
	if !s.demoChecked && (s.has("login") || s.has("signup") || s.has("third-party-login") || s.has("apple-login")) {
		out = append(out, "The app has a sign-in. Give App Review a working demo account, or turn on a demo mode, in App Review Information (2.1).")
	}
	if s.has("iap-purchase") {
		out = append(out, "Submit the in-app purchases with this version, each with its review screenshot (2.1).")
	}
	return out
}

// Metadata text rules. The repo's metadata/ files are what the App Store shows.
var (
	otherPlatformRe = regexp.MustCompile(`(?i)\b(android|google play|play store|windows phone|blackberry)\b`)
	placeholderRe   = regexp.MustCompile(`(?i)lorem ipsum|\bTODO\b|\bTBD\b|\bplaceholder\b|\bFIXME\b`)
	betaRe          = regexp.MustCompile(`(?i)\b(beta|test version|demo version|trial version)\b`)
	priceRe         = regexp.MustCompile(`(?i)\bfree\b|[$€£¥]\s?\d|\d\s?[$€£¥]|\b\d+% off\b|\bsale\b`)
)

// Folders in metadata/ that aren't a language.
var notLocaleDirs = setOf("review_information", "screenshots", "previews", "creative", "testflight",
	"subscriptions", "subscription_groups", "in_app_purchases")

var metadataTextFiles = []string{"name.txt", "subtitle.txt", "description.txt", "keywords.txt", "promotional_text.txt", "release_notes.txt"}

func checkMetadataText(r *preflightReport, cfg Config) {
	dir := cfg.MetadataPath()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() || notLocaleDirs[e.Name()] {
			continue
		}
		for _, file := range metadataTextFiles {
			path := filepath.Join(dir, e.Name(), file)
			text, ok := readText(path)
			if !ok {
				continue
			}
			rel := filepath.ToSlash(cfg.Rel(path))
			seen := map[string]bool{} // each rule once per file
			for i, line := range strings.Split(text, "\n") {
				at := &spot{rel, i + 1}
				if m := otherPlatformRe.FindString(line); m != "" && !seen["platform"] {
					seen["platform"] = true
					r.problem("metadata-other-platform", "2.3.10", at, "Mentions %q. The App Store listing can't name other platforms.", m)
				}
				if m := placeholderRe.FindString(line); m != "" && !seen["placeholder"] {
					seen["placeholder"] = true
					r.problem("metadata-placeholder", "2.1", at, "Placeholder text (%q).", m)
				}
				if m := betaRe.FindString(line); m != "" && !seen["beta"] {
					seen["beta"] = true
					r.warn("metadata-beta", "2.2", at, "Says %q. Betas and demos belong in TestFlight, not on the App Store.", m)
				}
				if (file == "name.txt" || file == "subtitle.txt") && priceRe.MatchString(line) && !seen["price"] {
					seen["price"] = true
					r.warn("metadata-price", "2.3.7", at, "The name and subtitle can't mention prices or sales.")
				}
			}
		}
	}
}

// readPlist reads an XML property list into maps, slices, strings, bools and numbers (as
// strings). Binary plists aren't read: Xcode keeps the ones in a repo as XML.
func readPlist(path string) (any, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if bytes.HasPrefix(raw, []byte("bplist")) {
		return nil, fmt.Errorf("binary plist")
	}
	d := xml.NewDecoder(bytes.NewReader(raw))
	d.Strict = false
	for {
		tok, err := d.Token()
		if err != nil {
			return nil, err
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local != "plist" {
			return plistValue(d, se)
		}
	}
}

func plistValue(d *xml.Decoder, se xml.StartElement) (any, error) {
	switch se.Name.Local {
	case "dict":
		m := map[string]any{}
		key := ""
		for {
			tok, err := d.Token()
			if err != nil {
				return nil, err
			}
			switch t := tok.(type) {
			case xml.StartElement:
				if t.Name.Local == "key" {
					var k string
					if err := d.DecodeElement(&k, &t); err != nil {
						return nil, err
					}
					key = strings.TrimSpace(k)
					continue
				}
				v, err := plistValue(d, t)
				if err != nil {
					return nil, err
				}
				m[key] = v
			case xml.EndElement:
				return m, nil
			}
		}
	case "array":
		var out []any
		for {
			tok, err := d.Token()
			if err != nil {
				return nil, err
			}
			switch t := tok.(type) {
			case xml.StartElement:
				v, err := plistValue(d, t)
				if err != nil {
					return nil, err
				}
				out = append(out, v)
			case xml.EndElement:
				return out, nil
			}
		}
	case "true", "false":
		if err := d.Skip(); err != nil {
			return nil, err
		}
		return se.Name.Local == "true", nil
	default: // string, integer, real, date, data
		var s string
		if err := d.DecodeElement(&s, &se); err != nil {
			return nil, err
		}
		return s, nil
	}
}
