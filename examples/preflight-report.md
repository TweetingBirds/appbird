# Preflight report for Journal

A mock App Review by [App Bird](https://github.com/TweetingBirds/appbird), December 5, 2026 09:30 EST (`com.example.journal`).

| [Likely rejections](#likely-rejections) | [Worth a look](#worth-a-look) | [Passed](#passed) | [Ignored](#ignored) |
|---|---|---|---|
| 3 | 10 | 16 | 1 |

**App Store Connect:** Version 1.0 (prepare for submission), first submission.

**3 likely rejection(s). Fix them before you submit.**

## Likely rejections

### ❌ [5.1.1 Data Collection and Storage: permission](https://developer.apple.com/app-store/review/guidelines/#5.1.1)

`Journal/Capture/ScanPage.swift:6`

The app asks for the camera, but no Info.plist has NSCameraUsageDescription. The app crashes when it asks, and App Review rejects it.

> Apps that collect user or usage data must secure user consent for the collection, even if such data is considered to be anonymous at the time of or immediately following collection. … Ensure your purpose strings clearly and completely describe your use of the data.

Rule: `usage-string.camera`

### ❌ [ITMS-91053 Privacy manifest: required reason APIs](https://developer.apple.com/documentation/bundleresources/describing-use-of-required-reason-api)

`Journal/Capture/ScanPage.swift:11`

The app uses file timestamps, but PrivacyInfo.xcprivacy gives no reason for NSPrivacyAccessedAPICategoryFileTimestamp. Without one App Store Connect turns the build away.

> Apps that use required reason APIs must declare the reasons in a privacy manifest (PrivacyInfo.xcprivacy). Uploads that use them without an approved reason are rejected.

Rule: `privacy-manifest.FileTimestamp`

### ❌ [App Store Connect: build](https://developer.apple.com/help/app-store-connect/manage-submissions-to-app-review/submit-for-review)

No build selected for this version. Pick one in App Store Connect on the version's page.

> Before App Review sees a version, App Store Connect needs a build, the listing in every language, screenshots, App Review details, an age rating and, for a first submission, a price.

Rule: `connect-build`

## Worth a look

### ⚠️ [5.1.1 Data Collection and Storage: permission](https://developer.apple.com/app-store/review/guidelines/#5.1.1)

`Journal.xcodeproj/project.pbxproj:2`

NSPhotoLibraryUsageDescription ("Needs photos") is too vague. App Review wants to know what the app does with the photo library, with an example.

> Apps that collect user or usage data must secure user consent for the collection, even if such data is considered to be anonymous at the time of or immediately following collection. … Ensure your purpose strings clearly and completely describe your use of the data.

Rule: `vague-usage-string.photos`

### ⚠️ [5.1.1(v) Data Collection and Storage: account sign-in](https://developer.apple.com/app-store/review/guidelines/#5.1.1)

`Journal/Account/SignUpView.swift:7`

The app seems to let people create an account, but there's no sign of a way to delete it. Apps that create accounts must let people delete them from inside the app.

> If your app supports account creation, you must also offer account deletion within the app.

Rule: `account-deletion`

### ⚠️ [5.1.2(i) Data Use and Sharing: third parties](https://developer.apple.com/app-store/review/guidelines/#5.1.2)

`Journal/Assistant/Prompts.swift:4`

The app sends data to a third-party AI service. If any of it is personal data, say so clearly in the app and get explicit permission before sending it.

> You must clearly disclose where personal data will be shared with third parties, including with third-party AI, and obtain explicit permission before doing so.

Rule: `third-party-ai`

### ⚠️ [Encryption export compliance](https://developer.apple.com/documentation/security/complying-with-encryption-export-regulations)

No Info.plist sets ITSAppUsesNonExemptEncryption, so every build waits for an export compliance answer in App Store Connect. Set it to NO if the app only uses encryption built into Apple's platforms (HTTPS, Keychain), or YES and add your documentation.

> Every build answers whether it uses non-exempt encryption. Setting ITSAppUsesNonExemptEncryption in Info.plist answers it at upload, so the build isn't held waiting for the answer.

Rule: `export-compliance`

### ⚠️ [5.1.1(i) Data Collection and Storage: privacy policies](https://developer.apple.com/app-store/review/guidelines/#5.1.1)

Found no link to a privacy policy in the app. Apps must link to it inside the app, not only in the App Store listing.

> All apps must include a link to their privacy policy in the App Store Connect metadata field and within the app in an easily accessible manner.

Rule: `privacy-policy-in-app`

### ⚠️ [Privacy manifest contents](https://developer.apple.com/documentation/bundleresources/privacy-manifest-files)

The privacy manifest has no NSPrivacyCollectedDataTypes. List what the app collects, or an empty list if it collects nothing, so the privacy report Xcode builds matches App Privacy.

> A privacy manifest lists the data the app collects (NSPrivacyCollectedDataTypes) and, if it tracks, the domains it tracks with (NSPrivacyTrackingDomains).

Rule: `privacy-manifest-collected-data`

### ⚠️ [2.3.1 Accurate Metadata: Notes for Review](https://developer.apple.com/app-store/review/guidelines/#2.3.1)

metadata/review\_information/notes.txt is empty or missing. Tell App Review what's new in this version and how to reach it; generic notes get rejected.

> All new features, functionality, and product changes must be described with specificity in the Notes for Review section of App Store Connect (generic descriptions will be rejected) and accessible for review.

Rule: `review-notes`

### ⚠️ [2.1 App Completeness](https://developer.apple.com/app-store/review/guidelines/#2.1)

`Journal/Account/SignUpView.swift:8`

The app has a sign-in, but the review notes don't mention a demo account. Give App Review working credentials (in App Review Information) or a demo mode, and say so in the notes.

> Submissions to App Review, including apps you make available for pre-order, should be final versions with all necessary metadata and fully functional URLs included; placeholder text, empty websites, and other temporary content should be scrubbed before submission. Make sure your app has been tested on-device for bugs and stability before you submit it, and include demo account info (and turn on your back-end service!) if your app includes a login.

Rule: `demo-account`

### ⚠️ [App Store Connect: screenshots](https://developer.apple.com/help/app-store-connect/manage-submissions-to-app-review/submit-for-review)

screenshots/en-US: no iPad screenshots. Apple requires a 13-inch (APP\_IPAD\_PRO\_3GEN\_129) or 12.9-inch (APP\_IPAD\_PRO\_129) set if the build runs on iPad.

> Before App Review sees a version, App Store Connect needs a build, the listing in every language, screenshots, App Review details, an age rating and, for a first submission, a price.

Rule: `connect-screenshots`

### ⚠️ [App Store Connect: screenshots](https://developer.apple.com/help/app-store-connect/manage-submissions-to-app-review/submit-for-review)

screenshots/en-US: There are iPhone screenshots but no iPhone Duo set (APP\_IPHONE\_DUO). From April 2027 iPhone apps need one, and submissions without it will be rejected.

> Before App Review sees a version, App Store Connect needs a build, the listing in every language, screenshots, App Review details, an age rating and, for a first submission, a price.

Rule: `connect-screenshots`

## Passed

- ✅ **[5.1.1 Data Collection and Storage: permission](https://developer.apple.com/app-store/review/guidelines/#5.1.1)**. The app asks for location, and NSLocationWhenInUseUsageDescription says why.
- ✅ **[ITMS-91053 Privacy manifest: required reason APIs](https://developer.apple.com/documentation/bundleresources/describing-use-of-required-reason-api)**. The app uses UserDefaults, and its privacy manifest gives a reason.
- ✅ **[2.5.1 Software Requirements: public APIs](https://developer.apple.com/app-store/review/guidelines/#2.5.1)**. No private API use found in 3 source file(s).
- ✅ **[2.5.2 Software Requirements: self-contained code](https://developer.apple.com/app-store/review/guidelines/#2.5.2)**. No runtime code loading or patching found.
- ✅ **[2.1 App Completeness](https://developer.apple.com/app-store/review/guidelines/#2.1)**. No placeholder text in the app.
- ✅ **[2.1 App Completeness](https://developer.apple.com/app-store/review/guidelines/#2.1)**. No local or private server addresses outside #if DEBUG.
- ✅ **[App Transport Security](https://developer.apple.com/documentation/bundleresources/information-property-list/nsapptransportsecurity)**. App Transport Security is on: NSAllowsArbitraryLoads isn't set.
- ✅ **[ITMS-90809 Deprecated API: UIWebView](https://developer.apple.com/documentation/uikit/uiwebview)**. No UIWebView.
- ✅ **[ITMS-90717 App Store icon](https://developer.apple.com/design/human-interface-guidelines/app-icons)**. The App Store icon is 1024 pixels and opaque (Journal/Assets.xcassets/AppIcon.appiconset/AppIcon-1024.png).
- ✅ **[2.3 Accurate Metadata](https://developer.apple.com/app-store/review/guidelines/#2.3)**. The listing text in 1 language(s) has no placeholders, beta wording, prices, other platforms or trademarks.
- ✅ **[App Store Connect: version](https://developer.apple.com/help/app-store-connect/manage-submissions-to-app-review/submit-for-review)**. The version exists and can be submitted.
- ✅ **[App Store Connect: listing](https://developer.apple.com/help/app-store-connect/manage-submissions-to-app-review/submit-for-review)**. The listing's text is complete in every language.
- ✅ **[App Store Connect: App Information](https://developer.apple.com/help/app-store-connect/manage-submissions-to-app-review/submit-for-review)**. Category, content rights and age rating are set.
- ✅ **[App Store Connect: App Review Information](https://developer.apple.com/help/app-store-connect/manage-submissions-to-app-review/submit-for-review)**. App Review contact details and sign-in are filled in.
- ✅ **[App Store Connect: price](https://developer.apple.com/help/app-store-connect/manage-submissions-to-app-review/submit-for-review)**. The app has a price (Free counts).
- ✅ **[App Store Connect: in-app purchases](https://developer.apple.com/help/app-store-connect/manage-submissions-to-app-review/submit-for-review)**. Subscriptions and in-app purchases are ready to submit.

## Ignored

### ➖ [4.8 Login Services](https://developer.apple.com/app-store/review/guidelines/#4.8)

`Journal/Account/SignUpView.swift:2`

The app offers a third-party sign-in but not Sign in with Apple. Offer Sign in with Apple, or another sign-in that limits data to name and email, lets people hide their email, and doesn't track them.

> Apps that use a third-party or social login service (such as Facebook Login, Google Sign-In, Log in with X, Sign In with LinkedIn, Login with Amazon, or WeChat Login) to set up or authenticate the user’s primary account with the app must also offer as an equivalent option another login service with the following features: the login service limits data collection to the user’s name and email address; the login service allows users to keep their email address private as part of setting up their account; and the login service does not collect interactions with your app for advertising purposes without consent.

**Ignored:** Google sign-in only imports from Google Photos; it never creates the Journal account.

Rule: `sign-in-with-apple`

## Check these yourself

- Run the release build on a real device and try every screen. Crashes and broken links are the most common rejection (2.1).
- Make the App Privacy answers in App Store Connect match what the app and its SDKs collect (5.1.1, 5.1.2).
- The repo has 3 change(s) App Store Connect doesn't have yet. Run \`appbird push\` before you submit.
- In App Store Connect, check App Privacy: the data collection answers and their publishing (Apple's API doesn't expose them).
- In App Store Connect, check Availability: the countries and regions the app is sold in.
- In App Store Connect, check Trader status, if the app is distributed in the EU (Digital Services Act).

---

Read 3 source file(s), 1 Info.plist(s) and 1 privacy manifest(s) in `/Users/you/Code/journal`. Quotes are from Apple's [App Review Guidelines](https://developer.apple.com/app-store/review/guidelines/) as of October 16, 2026. This is a scan of the code, not App Review: it can't see everything a reviewer does, and it can be wrong.
