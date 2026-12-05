package main

import "strings"

// A bundled copy of the parts of Apple's App Review Guidelines that `appbird preflight` checks
// against, so a finding can quote the rule it may break and link to it. Each quote is the
// guideline's own wording, cut to the sentences that apply.
//
// To refresh: open guidelinesURL, compare each quote below with the live text, update the
// quote and guidelinesUpdated, and add or retire entries as preflight's rules change.

const (
	guidelinesURL     = "https://developer.apple.com/app-store/review/guidelines/"
	guidelinesUpdated = "October 16, 2026" // the "Last Updated" date of the copy below
)

type guideline struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Quote string `json:"quote"`
	URL   string `json:"url"`
}

// gl makes an entry. Apple's page has anchors for numbered sections like 5.1.1 but not for
// lettered parts like 5.1.1(v), so those link to their section.
func gl(id, title, quote string) guideline {
	anchor := id
	if i := strings.IndexByte(anchor, '('); i > 0 {
		anchor = anchor[:i]
	}
	return guideline{ID: id, Title: title, Quote: quote, URL: guidelinesURL + "#" + anchor}
}

var guidelines = map[string]guideline{}

func init() {
	for _, g := range []guideline{
		gl("1.2", "User-Generated Content", "Apps that enable users to create, generate, upload, share, or otherwise contribute content … must include: A method for filtering objectionable material from being posted to the app; A mechanism to report offensive content and timely responses to concerns; The ability to block abusive users from the service; Published contact information so users can easily reach you"),
		gl("1.3", "Kids Category", "Kids Category apps may not send personally identifiable information or device information to third parties. Apps in the Kids Category should not include third-party analytics or third-party advertising."),
		gl("2.1", "App Completeness", "Submissions to App Review, including apps you make available for pre-order, should be final versions with all necessary metadata and fully functional URLs included; placeholder text, empty websites, and other temporary content should be scrubbed before submission. Make sure your app has been tested on-device for bugs and stability before you submit it, and include demo account info (and turn on your back-end service!) if your app includes a login."),
		gl("2.2", "Beta Testing", "Demos, betas, and trial versions of your app don’t belong on the App Store – use TestFlight instead."),
		gl("2.3", "Accurate Metadata", "Customers should know what they’re getting when they download or buy your app, so make sure all your app metadata, including privacy information, your app description, screenshots, and previews accurately reflect the app’s core experience and remember to keep them up-to-date with new versions."),
		gl("2.3.1", "Accurate Metadata: Notes for Review", "All new features, functionality, and product changes must be described with specificity in the Notes for Review section of App Store Connect (generic descriptions will be rejected) and accessible for review."),
		gl("2.3.3", "Accurate Metadata: screenshots", "Screenshots should show the app in use, and not merely the title art, login page, or splash screen."),
		gl("2.3.7", "Accurate Metadata: names and keywords", "Metadata such as app names, subtitles, screenshots, and previews should not include prices, terms, or descriptions that are not specific to the metadata type."),
		gl("2.3.10", "Accurate Metadata: other platforms", "Make sure your app is focused on the experience of the Apple platforms it supports, and don’t include names, icons, or imagery of other mobile platforms or alternative app marketplaces in your app or metadata, unless there is specific, approved interactive functionality."),
		gl("2.4.5", "Mac App Store requirements", "Apps distributed via the Mac App Store have some additional requirements to keep in mind: (i) They must be appropriately sandboxed, and follow macOS File System Documentation."),
		gl("2.4.1", "Hardware Compatibility: iPad", "To ensure people get the most out of your app, iPhone apps should run on iPad whenever possible."),
		gl("2.5.1", "Software Requirements: public APIs", "Apps may only use public APIs and must run on the currently shipping OS."),
		gl("2.5.2", "Software Requirements: self-contained code", "Apps should be self-contained in their bundles, and may not read or write data outside the designated container area, nor may they download, install, or execute code which introduces or changes features or functionality of the app, including other apps."),
		gl("2.5.4", "Software Requirements: background services", "Multitasking apps may only use background services for their intended purposes: VoIP, audio playback, location, task completion, local notifications, etc."),
		gl("3.1.1", "In-App Purchase", "If you want to unlock features or functionality within your app, (by way of example: subscriptions, in-game currencies, game levels, access to premium content, or unlocking a full version), you must use in-app purchase. … you should make sure you have a restore mechanism for any restorable in-app purchases."),
		gl("3.1.2", "Subscriptions", "Before asking a customer to subscribe, you should clearly describe what the user will get for the price. … Ensure you clearly communicate the requirements described in Schedule 2 of the Apple Developer Program License Agreement."),
		gl("4.2", "Minimum Functionality", "Your app should include features, content, and UI that elevate it beyond a repackaged website. If your app is not particularly useful, unique, or “app-like,” it doesn’t belong on the App Store."),
		gl("4.8", "Login Services", "Apps that use a third-party or social login service (such as Facebook Login, Google Sign-In, Log in with X, Sign In with LinkedIn, Login with Amazon, or WeChat Login) to set up or authenticate the user’s primary account with the app must also offer as an equivalent option another login service with the following features: the login service limits data collection to the user’s name and email address; the login service allows users to keep their email address private as part of setting up their account; and the login service does not collect interactions with your app for advertising purposes without consent."),
		gl("5.1.1", "Data Collection and Storage: permission", "Apps that collect user or usage data must secure user consent for the collection, even if such data is considered to be anonymous at the time of or immediately following collection. … Ensure your purpose strings clearly and completely describe your use of the data."),
		gl("5.1.1(i)", "Data Collection and Storage: privacy policies", "All apps must include a link to their privacy policy in the App Store Connect metadata field and within the app in an easily accessible manner."),
		gl("5.1.1(v)", "Data Collection and Storage: account sign-in", "If your app supports account creation, you must also offer account deletion within the app."),
		gl("5.1.2", "Data Use and Sharing", "You must receive explicit permission from users via the App Tracking Transparency APIs to track their activity."),
		gl("5.2.1", "Intellectual Property", "Don’t use protected third-party material such as trademarks, copyrighted works, or patented ideas in your app without permission, and don’t include misleading, false, or copycat representations, names, or metadata in your app bundle or developer name."),
		gl("5.1.2(i)", "Data Use and Sharing: third parties", "You must clearly disclose where personal data will be shared with third parties, including with third-party AI, and obtain explicit permission before doing so."),
	} {
		guidelines[g.ID] = g
	}
	// Upload and submission requirements that aren't App Review guidelines. The quote is a
	// summary in App Bird's words, so reports don't put it in quotation marks.
	for _, g := range []guideline{
		{ID: "ITMS-90809", Title: "Deprecated API: UIWebView",
			Quote: "App Store Connect no longer accepts apps or updates that use UIWebView. Use WKWebView instead.",
			URL:   "https://developer.apple.com/documentation/uikit/uiwebview"},
		{ID: "ITMS-90717", Title: "App Store icon",
			Quote: "The 1024 by 1024 App Store icon must be present and can't be transparent or contain an alpha channel.",
			URL:   "https://developer.apple.com/design/human-interface-guidelines/app-icons"},
		{ID: "Export compliance", Title: "Encryption export compliance",
			Quote: "Every build answers whether it uses non-exempt encryption. Setting ITSAppUsesNonExemptEncryption in Info.plist answers it at upload, so the build isn't held waiting for the answer.",
			URL:   "https://developer.apple.com/documentation/security/complying-with-encryption-export-regulations"},
		{ID: "ITMS-91061", Title: "Third-party SDK privacy manifests",
			Quote: "SDKs on Apple's list of commonly used third-party SDKs must include a privacy manifest, and binary copies must be signed. Uploads that include one without a manifest are rejected.",
			URL:   "https://developer.apple.com/support/third-party-SDK-requirements/"},
		{ID: "Privacy manifest", Title: "Privacy manifest contents",
			Quote: "A privacy manifest lists the data the app collects (NSPrivacyCollectedDataTypes) and, if it tracks, the domains it tracks with (NSPrivacyTrackingDomains).",
			URL:   "https://developer.apple.com/documentation/bundleresources/privacy-manifest-files"},
		{ID: "Screenshots", Title: "Screenshot specifications",
			Quote: "App Store Connect needs screenshots for each device family the app runs on, in the sizes it lists.",
			URL:   "https://developer.apple.com/help/app-store-connect/reference/screenshot-specifications"},
		{ID: "App Store Connect", Title: "Ready to submit (appbird check)",
			Quote: "Before App Review sees a version, App Store Connect needs a build, the listing in every language, screenshots, App Review details, an age rating and, for a first submission, a price.",
			URL:   "https://developer.apple.com/help/app-store-connect/manage-submissions-to-app-review/submit-for-review"},
		{ID: "iPad multitasking", Title: "iPad orientations",
			Quote: "An iPad app that supports multitasking must support all four interface orientations, unless it requires full screen (UIRequiresFullScreen).",
			URL:   "https://developer.apple.com/documentation/bundleresources/information-property-list/uisupportedinterfaceorientations"},
	} {
		guidelines[g.ID] = g
	}
	// Not an App Review guideline, but App Review may ask about it.
	guidelines["ATS"] = guideline{ID: "ATS", Title: "App Transport Security",
		Quote: "App Transport Security requires secure network connections over HTTPS. Exceptions should be limited to the domains that need them, with a reason.",
		URL:   "https://developer.apple.com/documentation/bundleresources/information-property-list/nsapptransportsecurity"}
	// Not an App Review guideline, but App Store Connect turns away the upload without it.
	guidelines["ITMS-91053"] = guideline{ID: "ITMS-91053", Title: "Privacy manifest: required reason APIs",
		Quote: "Apps that use required reason APIs must declare the reasons in a privacy manifest (PrivacyInfo.xcprivacy). Uploads that use them without an approved reason are rejected.",
		URL:   "https://developer.apple.com/documentation/bundleresources/describing-use-of-required-reason-api"}
}

// guidelineFor finds the bundled entry for an ID like "5.1.1(v)" or "2.4.5(i)", falling back
// to the parent section.
func guidelineFor(id string) (guideline, bool) {
	for id != "" {
		if g, ok := guidelines[id]; ok {
			return g, true
		}
		i := len(id) - 1
		for i > 0 && id[i] != '(' && id[i] != '.' {
			i--
		}
		id = id[:i]
	}
	return guideline{}, false
}
