# Preflight report for Journal

A mock App Review by [App Bird](https://github.com/TweetingBirds/appbird), December 5, 2026 09:30 EST (`com.example.journal`).

| [Likely rejections](#likely-rejections) | [Worth a look](#worth-a-look) | [Ignored](#ignored) |
|---|---|---|
| 2 | 3 | 1 |

**2 likely rejection(s). Fix them before you submit.**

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
- The app has a sign-in. Give App Review a working demo account, or turn on a demo mode, in App Review Information (2.1).

---

Read 3 source file(s), 1 Info.plist(s) and 1 privacy manifest(s) in `/Users/you/Code/journal`. Quotes are from Apple's [App Review Guidelines](https://developer.apple.com/app-store/review/guidelines/) as of October 16, 2026. This is a scan of the code, not App Review: it can't see everything a reviewer does, and it can be wrong.
