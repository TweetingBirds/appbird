<h1>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/appbird-logo-dark.svg">
    <img src="assets/appbird-logo-light.svg" alt="App Bird" height="72">
  </picture>
</h1>

Metadata as code. PreFlight before TestFlight. App Bird compares plain text files (and, if you want, your screenshots and artwork) with App Store Connect and TestFlight, shows you the difference, and writes it through the App Store Connect API when you say so.

```
$ appbird diff
Version 1.1 (PREPARE_FOR_SUBMISSION, editable)

update 1.1 en-US
  ~ en-US/promotional_text: 'Rate it in one tap.' → 'Rate it in one tap, now in German.'
  ~ en-US/description
      @@ -3,1 +3,1 @@
      -Every visit, kept whole
      +Every journal entry, kept whole

$ appbird push
Write 2 change(s) to App Store Connect? [y/N] y
→ update 1.1 en-US
Done: 2 change(s) written. Nothing was submitted for review.
```

- **One binary, no dependencies.** A single static executable for macOS (Apple silicon and Intel), Linux and Windows. No Ruby, no gems, no Python, no OpenSSL.
- **Safe by default.** `diff` only reads. `push` shows the diff and asks first. App Bird never submits anything for review (App Review or TestFlight's Beta App Review), never releases a version, never adds or removes testers, never deletes a localization, and never touches prices, availability, or your App Review contact details.
- **fastlane-compatible layout.** The text files use fastlane deliver's names (`metadata/en-US/description.txt`), so you can move between the two.
- **Works for any app.** One small `appbird.json` per app repo, and one per platform if it ships on iOS, macOS, tvOS or visionOS.
- **Easy to hand to an AI agent.** Copy-paste prompts below [set it up for you](#set-it-up-with-an-ai-agent).

## Install

```sh
curl -fsSL https://raw.githubusercontent.com/TweetingBirds/appbird/main/install.sh | sh
```

That downloads the right binary from the [latest release](https://github.com/TweetingBirds/appbird/releases), checks its SHA-256, and puts it in `/usr/local/bin` (`APPBIRD_DIR=~/bin` to change that, `APPBIRD_VERSION=0.1.0` to pin one). You can also download a release by hand, or build it with Go 1.22 or later:

```sh
go install github.com/TweetingBirds/appbird@latest
```

A binary downloaded with a browser on macOS is quarantined by Gatekeeper. `xattr -d com.apple.quarantine appbird` clears that. `curl` and `go install` don't set the flag.

### Update

```sh
appbird update            # install the latest release over this binary
appbird update --check    # only say whether a newer one is out
appbird update 0.7.1      # install a specific release, for example to go back one
```

`update` downloads the release for your OS and CPU, checks it against the release's `checksums.txt`, makes sure the new binary runs, and only then replaces the old one. If App Bird lives somewhere you can't write, like `/usr/local/bin`, run `sudo appbird update`. A binary built with `go install` updates the same way it was installed.

About once a day, a command run in a terminal ends with a one-line note when a newer release is out. It checks GitHub in the background while the command runs, and never in CI (when `CI` is set), with `--json`, or when output goes to a pipe or file. Set `APPBIRD_NO_UPDATE_CHECK=1` to turn it off.

## Set up an app

```sh
cd my-app
appbird init com.example.myapp     # writes appbird.json (add --platform MAC_OS for a Mac app)
export ASC_KEY_ID=… ASC_ISSUER_ID=… ASC_PRIVATE_KEY_PATH=~/.appstoreconnect/private_keys/AuthKey_….p8
appbird status                     # versions, and which one is editable
appbird pull                       # writes metadata/ from what's in App Store Connect now
git add appbird.json metadata && git commit -m "Track App Store metadata"
```

From then on, edit the files, open a pull request, run `appbird diff`, and `appbird push` once it's merged.

`appbird.json`:

```json
{
  "bundle_id": "com.example.myapp",
  "platform": "IOS",
  "metadata_dir": "metadata"
}
```

`platform` is `IOS` (the default), `MAC_OS`, `TV_OS` or `VISION_OS`. If your app ships on more than one, see [Apps on more than one platform](#apps-on-more-than-one-platform).

## Apps on more than one platform

One config file manages one platform's App Store versions. App Bird asks App Store Connect only for versions of the `platform` it names, so `status`, `diff`, `push`, `pull`, `media` and `--app-version` all see that platform alone. The `--platform` flag only matters to `appbird init`. Every other command reads the platform from the config.

Apple Watch apps and iMessage apps aren't platforms of their own here. They're part of the iOS version, so they use `IOS`, and their screenshots go in the `APP_WATCH_…` and `IMESSAGE_APP_…` folders next to the iPhone and iPad ones.

`appbird init` names the config after the platform, so each platform gets its own config and metadata folder:

| `--platform` | Config | Metadata folder |
|---|---|---|
| `IOS` (default) | `appbird.json` | `metadata/` |
| `MAC_OS` | `appbird.macos.json` | `metadata-macos/` |
| `TV_OS` | `appbird.tvos.json` | `metadata-tvos/` |
| `VISION_OS` | `appbird.visionos.json` | `metadata-visionos/` |

Commands look for `appbird.json` first. Without one, they use the only `appbird.<platform>.json` in the folder, so a Mac-only app never needs `-c`. When there's more than one config (for example, an app record in App Store Connect with both an iOS and a macOS version, a universal purchase), pick a platform other than the one in `appbird.json` with `-c`:

```
appbird.json               {"bundle_id": "com.example.myapp", "platform": "IOS",    "metadata_dir": "metadata"}
appbird.macos.json         {"bundle_id": "com.example.myapp", "platform": "MAC_OS", "metadata_dir": "metadata-macos"}
metadata/
metadata-macos/
```

```sh
appbird init com.example.myapp                          # writes appbird.json
appbird init com.example.myapp --platform MAC_OS        # writes appbird.macos.json
appbird pull                                            # iOS
appbird pull -c appbird.macos.json                      # macOS
appbird diff -c appbird.macos.json
appbird media diff -c appbird.macos.json --app-version 2.0
```

**What each platform has of its own, and what they share.** Some of the listing belongs to each platform's version. The rest belongs to the app and is the same on every platform:

| Per platform (one copy in each metadata folder) | Shared by the whole app |
|---|---|
| `description`, `keywords`, `promotional_text`, `release_notes`, `support_url`, `marketing_url` | `name`, `subtitle`, `privacy_url`, `privacy_choices_url` (App Info) |
| `copyright.txt`, `review_information/notes.txt` | `eula.txt` |
| `testflight/<locale>/what_to_test.txt` (goes to that platform's newest build) | the rest of `testflight/<locale>/`: `description`, `feedback_email`, `marketing_url`, `privacy_url` (TestFlight test information) |
| `screenshots/`, `previews/`, and where creative assets are placed | `subscriptions/`, `subscription_groups/`, and the Asset Library that creative assets are uploaded to |

Keep each shared file in **one** metadata folder only. `pull` writes every file into whichever folder you pulled into, so after pulling the second platform, delete its copies of the shared files (`name.txt`, `subtitle.txt`, the privacy URLs, `eula.txt`, `subscriptions/`, `subscription_groups/`, and every file in `testflight/<locale>/` except `what_to_test.txt`). A missing file isn't managed, so the other config keeps owning them. If both folders keep a shared file and the two copies differ, each `push` overwrites the other's text.

Things App Bird doesn't check for you:

- **The platform value in a config you wrote by hand.** `appbird init` refuses an unknown platform, but a typo such as `MACOS` typed into a config later isn't caught offline. `status` then lists no versions, and `diff` reports that the app has no App Store version yet.
- **Display types against the platform.** `media validate` accepts every display type Apple has, whatever the platform. Use the ones for that platform: `APP_DESKTOP` and `DESKTOP` for macOS, `APP_APPLE_TV` and `APPLE_TV` for tvOS, `APP_APPLE_VISION_PRO` and `APPLE_VISION_PRO` for visionOS, and the iPhone, iPad, Watch and iMessage ones for iOS.

In CI, run each step once per config (`appbird diff`, then `appbird diff -c appbird.macos.json`), and add the second metadata folder (such as `metadata-macos/**`) to the workflow's `pull_request` paths filter. The filter already matches every `appbird*.json`.

## Google Play (preview)

App Bird can read an app's Google Play store listing and compare it with files in the repo. This first step is **read-only**: `validate`, `status`, `pull` and `diff` work; `push`, `check`, `preflight`, `media` and `create-version` say they don't support Play yet.

```sh
appbird init com.example.myapp --platform ANDROID   # writes appbird.android.json
export PLAY_SERVICE_ACCOUNT_PATH=~/keys/play-service-account.json
appbird status -c appbird.android.json              # default language, listings, tracks and releases
appbird pull -c appbird.android.json                # writes metadata-android/ from Google Play
appbird diff -c appbird.android.json
```

`appbird.android.json` uses the app's package name instead of a bundle ID:

```json
{
  "package_name": "com.example.myapp",
  "platform": "ANDROID",
  "metadata_dir": "metadata-android"
}
```

In a repo with only an Android config, `-c` isn't needed. Next to an iOS `appbird.json`, plain commands use the iOS one, as with the other platforms.

**Files.** The names match fastlane supply, so an existing `fastlane/metadata/android` folder works as `metadata_dir`:

| File | Google Play field | Limit |
|---|---|---|
| `<language>/title.txt` | App name | 30 |
| `<language>/short_description.txt` | Short description | 80 |
| `<language>/full_description.txt` | Full description | 4000 |
| `<language>/video.txt` | Promo video (YouTube URL) | |
| `default_language.txt` | Default language | |
| `contact_email.txt`, `contact_website.txt`, `contact_phone.txt` | Store listing contact details | |

Language folders use Play's codes (`en-US`, `de-DE`, `ja-JP`, `ko-KR`), which differ from App Store Connect's in places. fastlane's `images/` and `changelogs/` folders are skipped for now.

**Service account key.**

1. In [Google Cloud Console](https://console.cloud.google.com/), pick or create a project, enable the **Google Play Android Developer API**, create a service account, and download a JSON key for it. Keep it in a password manager, never in a repo.
2. In [Play Console › Users and permissions](https://play.google.com/console/users-and-permissions), invite the service account's email and give it access to the app. Viewing app information is enough while App Bird only reads.
3. The API only sees an app after its first build has been uploaded in Play Console.

App Bird reads `PLAY_SERVICE_ACCOUNT_PATH` (path to the JSON key) or `PLAY_SERVICE_ACCOUNT` (the JSON itself, for CI secrets and `op run`), and falls back to `GOOGLE_APPLICATION_CREDENTIALS`.

**How it reads.** Play's API works in *edits*, a kind of transaction. App Bird opens one, reads the listing, and deletes it without committing, so nothing changes in Play Console.

**What's next.** Google reviews every store listing change, and committing an edit sends it for review. So when `push` comes to Play, it will say so before it asks, refuse to cancel a review that's already running, and never touch tracks, releases, rollouts, testers or prices. Turning on [managed publishing](https://support.google.com/googleplay/android-developer/answer/9859654) keeps approved changes from going live until you press Publish.

## API key

1. In [App Store Connect › Users and Access › Integrations › App Store Connect API](https://appstoreconnect.apple.com/access/integrations/api), generate a **Team key** with the **App Manager** role (Admin works too).
2. Download the `.p8` file. Apple lets you download it **once**. Keep it in a password manager or `~/.appstoreconnect/private_keys/`, never in a repo.
3. Note the **Key ID** and the **Issuer ID** shown on that page.

App Bird reads:

| Variable | Value |
|---|---|
| `ASC_KEY_ID` | the Key ID |
| `ASC_ISSUER_ID` | the Issuer ID (leave unset for an *individual* key) |
| `ASC_PRIVATE_KEY_PATH` | path to the `.p8` file, **or** |
| `ASC_PRIVATE_KEY` | the file's contents (for CI secrets; `\n` escapes are fine) |

Without either key variable, App Bird looks for `AuthKey_<KEY_ID>.p8` in `./private_keys`, `~/private_keys`, `~/.private_keys` and `~/.appstoreconnect/private_keys`, the same places Apple's `altool` uses.

### Keep the key in 1Password

With the [1Password CLI](https://developer.1password.com/docs/cli/), the key never has to sit on disk. Store the Key ID and Issuer ID as fields on an item and attach the `.p8` file to it, then write an env file that holds only `op://` references, such as `~/.config/appbird/op.env`:

```sh
ASC_KEY_ID="op://Private/App Bird/Key ID"
ASC_ISSUER_ID="op://Private/App Bird/Issuer ID"
ASC_PRIVATE_KEY="op://Private/App Bird/AuthKey_XXXXXXXXXX.p8"
```

Use your own vault, item and field names. A file attachment is referenced by its file name, and `op run` passes its contents, which is what `ASC_PRIVATE_KEY` expects. Then add an alias to your shell profile:

```sh
alias ab='op run --env-file ~/.config/appbird/op.env -- appbird'
```

`ab status`, `ab diff` and `ab check` now unlock 1Password (Touch ID, if it's turned on) and the secrets exist only for that one command. The env file has no secrets in it, so it's safe to keep in your dotfiles.

## Set it up with an AI agent

If you use an AI coding agent (Claude Code, Codex, Cursor, Copilot and the like), you can paste one of these prompts into it from your app's repo. Each one tells the agent to stop and ask before anything that writes to App Store Connect, and to keep your API key out of the repo and out of the chat.

The agent can't create the API key for you. Do the three [API key](#api-key) steps yourself first, and export the variables in the shell the agent runs in (or put the `.p8` file in `~/.appstoreconnect/private_keys/`).

**Install App Bird and start tracking this app's metadata**

```text
Set up App Bird (https://github.com/TweetingBirds/appbird) in this repo so the App Store
listing lives in files here. Read its README first and follow it.

1. Install the binary if `appbird version` doesn't work:
   curl -fsSL https://raw.githubusercontent.com/TweetingBirds/appbird/main/install.sh | sh
   If /usr/local/bin isn't writable without sudo, use APPBIRD_DIR=$HOME/.local/bin and
   make sure that folder is on PATH.
2. Find the app's bundle ID and platform from the Xcode project (PRODUCT_BUNDLE_IDENTIFIER
   and SDKROOT) and confirm them with me. Platform is IOS, MAC_OS, TV_OS or VISION_OS.
   Then run: appbird init <bundle id> --platform <platform>
3. Check that ASC_KEY_ID, ASC_ISSUER_ID and ASC_PRIVATE_KEY_PATH (or ASC_PRIVATE_KEY) are
   set. Don't print their values, and never ask me to paste the key into the chat. If
   they're missing, tell me and wait.
4. Run `appbird status`, then `appbird pull` to write the metadata folder from App Store
   Connect, then `appbird validate`. Show me the output.
5. Make sure no .p8 file is inside the repo, then commit the config and metadata folder that
   init wrote (appbird.json and metadata/ for iOS, appbird.macos.json and metadata-macos/
   for macOS, and so on) on a new branch.

Don't run `appbird push` or `appbird media push`. I'll do that myself.
```

**Add the GitHub Actions workflow**

```text
Add App Bird's CI workflow to this repo. Copy
https://raw.githubusercontent.com/TweetingBirds/appbird/main/examples/app-store-metadata.yml
to .github/workflows/app-store-metadata.yml. Set APPBIRD_VERSION in it to the latest
release from https://github.com/TweetingBirds/appbird/releases. If the repo's App Bird
config (appbird.json, or appbird.<platform>.json for a non-iOS app) uses a metadata_dir
other than "metadata", update the pull_request paths filter to match. If the repo has more
than one config, run each appbird step once per config with -c.
Then tell me to add ASC_KEY_ID, ASC_ISSUER_ID and ASC_PRIVATE_KEY (the whole .p8 file) as
repository secrets under Settings › Secrets and variables › Actions. Don't add the secrets
or the key file yourself. Open a pull request with the change.
```

**Move from fastlane deliver**

```text
This repo uses fastlane deliver for App Store metadata. Set up App Bird
(https://github.com/TweetingBirds/appbird) to read the same text files: install it as
its README says, run `appbird init <bundle id> --platform <platform>` with the app's
bundle ID, and set "metadata_dir" in the config it wrote to the existing fastlane metadata
folder (usually fastlane/metadata). Run `appbird validate` and tell me what it reports;
fastlane-only files (such as primary_category.txt or a default/ folder) may show up there.
Then run `appbird diff` and show me what differs from App Store Connect.
Don't move or delete any fastlane files, and don't push. Screenshots use a different
folder layout in App Bird (see the Media section of its README), so leave them for now.
```

**Edit the listing**

```text
Update this app's App Store listing in metadata/ (App Bird, see appbird.json):
<what you want: new release notes for 1.3, a German localization, sharper keywords, ...>
Follow the file rules in https://github.com/TweetingBirds/appbird#files: one field per
file, and respect the character limits (name and subtitle 30, keywords 100, promotional
text 170, description and release notes 4000). Run `appbird validate` and fix anything
it reports, then run `appbird diff` and show me the result. Commit on a branch and open a
pull request. Don't run `appbird push`.
```

## Commands

| Command | What it does |
|---|---|
| `appbird init <bundle id> [--platform X]` | Write `appbird.json` here, or `appbird.<platform>.json` for a platform other than iOS. |
| `appbird validate` | Check the files offline: character limits, URLs, locale codes, stray files. No key needed. |
| `appbird status [--json]` | List the app's versions and their states, and the newest TestFlight build. |
| `appbird diff [--exit-code] [--json]` | Show what differs, App Store and TestFlight text. Read-only. `--exit-code` exits 2 when something differs. |
| `appbird push [--yes]` | Show the diff, ask, then write it. `--yes` skips the question (needed off a terminal). |
| `appbird pull [--locale xx]` | Overwrite the repo's files with App Store Connect's text. Review with `git diff`. |
| `appbird media validate\|diff\|push\|pull` | The same for screenshots, app previews and creative assets. See [Media](#media). |
| `appbird create-version <1.2> [--yes]` | Create the next App Store version, so you can push to it. Asks first. |
| `appbird check [--json]` | Is the version ready to submit? Lists what's missing or invalid. Read-only. Exits 1 when it isn't ready. See [Ready to submit?](#ready-to-submit). |
| `appbird preflight [path] [--binary App.ipa] [--report file] [--offline] [--json]` | A mock App Review of the app's code. Flags what often gets apps rejected, cites the guideline, lists what passed, and adds `check`'s results when there's an API key. `--binary` also scans a built app for private APIs. Read-only. Exits 1 on a likely rejection. See [Preflight](#preflight-a-mock-app-review). |
| `appbird version` | Print the version next to the App Bird owl (in pixels on terminals with 256 or 24-bit color). `--line`, or `APPBIRD_OWL=line` in your environment, shows the line owl instead. `--version` prints one plain line for scripts. |

`diff`, `push`, `pull`, `check` and `media` take `--app-version 1.2` to pick a version. By default App Bird uses the version you're preparing, or the live one if there isn't one. `diff`, `push` and `pull` also take `--build 45` to pick a TestFlight build. See [TestFlight](#testflight).

**What can change when.** Apple only accepts most edits while a version is being prepared (or after it was rejected). With only a live version, `push` writes the promotional text, subscription copy, the EULA and TestFlight text, and lists everything else as waiting. Run `appbird create-version 1.2` (Apple copies the live version's text into it) and push again.

**If a push stops partway.** App Bird writes one step at a time and stops at the first one that fails. It then lists the steps it wrote and the ones it didn't. Every run works from App Store Connect's current state, so `appbird diff` shows what's left and `appbird push` again finishes the job. App Bird never sends a create twice on its own, so a dropped connection can't make a duplicate; if the failed step was a create, it tells you it may or may not have gone through.

**For scripts.** `status --json`, `diff --json` and `media diff --json` print JSON instead of text: the app, the chosen version, the `testflight_build` (or `null`), each `steps[]` entry with its `changes[]` (`field`, `old`, `new`), the `waiting[]` changes with a `reason`, and `notes[]`. Warnings go to stderr. `check --json` prints `ready`, `first_submission`, `pending_changes`, `problems[]` and `warnings[]` (each a `field` and a `message`), and `not_checked[]`. `preflight --json` prints `app`, `app_name`, `app_icon`, `binary` and `binaries` (with `--binary`), `problems[]`, `warnings[]`, `passed[]` and `ignored[]` (each a `rule`, `severity`, `message`, `file`, `line` and the `guideline` it cites), `unused_ignores[]`, `reminders[]` and `app_store_connect` (`checked`, a `note` when it wasn't, and the `version`, `state`, `submission`, `build` and `not_checked[]` when it was). These field names won't change within a major version.

## Ready to submit?

`appbird check` goes through what App Review needs for the version you're preparing and lists what's missing. It never submits anything; when it says the version is ready, you submit in App Store Connect.

```
$ appbird check
Journal IOS 1.0 (PREPARE_FOR_SUBMISSION), first submission

Problems (3):
  ✗ build: no build selected for this version. Pick one in App Store Connect on the version's page.
  ✗ en-US/privacy_url: missing: Apple requires a privacy policy URL.
  ✗ review contact: missing phone. Add it under App Review Information in App Store Connect.

Warnings (1):
  ! screenshots/en-US: no iPad screenshots. Apple requires a 13-inch (APP_IPAD_PRO_3GEN_129) or 12.9-inch (APP_IPAD_PRO_129) set if the build runs on iPad.

Check these in App Store Connect yourself:
  - App Privacy: the data collection answers and their publishing (Apple's API doesn't expose them)
  - Availability: the countries and regions the app is sold in
  - Trader status, if the app is distributed in the EU (Digital Services Act)

Not ready to submit: 3 problem(s).
```

It counts the repo as pushed: a field the repo manages is checked with the repo's value, everything else with App Store Connect's. If the repo has changes App Store Connect doesn't, it says so and tells you to `appbird push` first.

What it checks:

- **The version** is one you can still submit (not already in review or live), and it has a **build** selected that has finished processing, hasn't expired, and has an export compliance answer.
- **Every language** has a name and privacy policy URL (App Info), and a description, keywords and support URL (the version). Updates also need release notes; a first version can't have them, so a `release_notes.txt` there only warns. The app's primary language needs a listing. Character limits and URLs are checked as `validate` does.
- **Screenshots** in the primary language (other languages fall back to them): on iOS, App Store Connect prefers a 6.9-inch, 6.5-inch or 6.3-inch iPhone set and a 13-inch iPad set, since it scales the smaller sizes from those, so a missing preferred size is a warning. Apple's API doesn't say whether a build runs on iPad, so a missing iPad set only warns. Mac, Apple TV and Vision Pro need their one size. Screenshots that failed to process are problems in any language. An iOS app with iPhone screenshots but no iPhone Duo set (`APP_IPHONE_DUO`) gets a warning, which becomes a problem on April 1, 2027, when Apple starts requiring it.
- **App Info settings:** a primary category, the content rights declaration, and an answered age rating questionnaire.
- **Copyright**, and the **App Review contact** name, phone and email (whether they're set, never their values), plus the demo account if you marked one required.
- **A price** on a first submission. App Bird reads the price schedule but never changes it.
- **In-app purchases and subscriptions** that are missing metadata, or ready but not yet attached to a version, as warnings.

A first submission is one where the platform has never had a version on the App Store.

## Preflight: a mock App Review

`appbird check` asks whether App Store Connect has everything it needs. `appbird preflight` asks whether App Review is likely to turn the app down. It reads the app's own repo (Swift and Objective-C source, Info.plist files and `INFOPLIST_KEY_` build settings, entitlements, privacy manifests, and the `metadata/` text) and flags the patterns that most often get apps rejected. It also lists what passed, so a report shows what the app already does right. It never builds the app and changes no files.

With an API key set, preflight also runs [`appbird check`](#ready-to-submit) and folds its results into the report as `connect-…` rules: the build, the listing, screenshots, App Information, App Review Information, price and products. Without a key, or with `--offline`, it skips App Store Connect, says so, and needs nothing but the repo.

```
$ appbird preflight
Preflight: a mock App Review of /Users/me/Code/journal
Read 186 source file(s), 2 Info.plist(s), 1 privacy manifest(s). Guidelines as of October 16, 2026.
App Store Connect: Version 1.0 (prepare for submission), first submission, build 42.

Likely rejections (1):
  ✗ 5.1.1 Data Collection and Storage: permission (Journal/Scanner.swift:12)
    The app asks for the camera, but no Info.plist has NSCameraUsageDescription. The app crashes when it asks, and App Review rejects it.
    https://developer.apple.com/app-store/review/guidelines/#5.1.1
    rule: usage-string.camera

Worth a look (1):
  ! 5.1.1(v) Data Collection and Storage: account sign-in (Journal/Account/SignUp.swift:40)
    The app seems to let people create an account, but there's no sign of a way to delete it. …
    https://developer.apple.com/app-store/review/guidelines/#5.1.1
    rule: account-deletion

Passed (14):
  ✓ ITMS-90717 App Store icon
    The App Store icon is 1024 pixels and opaque (Journal/Assets.xcassets/AppIcon.appiconset/AppIcon-1024.png).
  ✓ App Store Connect: build
    A processed build is selected for the version.
  …

1 likely rejection(s). Fix them before you submit.
```

**Likely rejections** are things the scan is sure of. **Worth a look** are patterns App Review often rejects that the code alone can't settle. Every finding names the guideline, quotes it, and links to it. App Bird carries its own copy of the guidelines it checks against, dated with Apple's "Last Updated" day, so a report says which version it used.

What it looks for:

| Rule | Guideline | What |
|---|---|---|
| `usage-string.<kind>` | 5.1.1 | A permission prompt (camera, microphone, photos, location, contacts, calendars, Health, tracking, Bluetooth, Face ID, motion, NFC, local network and more) with no usage string. The app crashes when it asks. |
| `vague-usage-string.<kind>` | 5.1.1 | A usage string too short or generic to say what the data is for. |
| `privacy-manifest.<category>` | ITMS-91053 | A required reason API (UserDefaults, file timestamps, boot time, disk space, active keyboards) with no reason in `PrivacyInfo.xcprivacy`. App Store Connect turns the upload away. |
| `account-deletion` | 5.1.1(v) | Account creation with no in-app way to delete the account. |
| `sign-in-with-apple` | 4.8 | A third-party sign-in (Google, Facebook, …) without Sign in with Apple or an equivalent. |
| `tracking-idfa`, `tracking-sdk` | 5.1.2 | The advertising identifier or an ad or attribution SDK without App Tracking Transparency. |
| `third-party-ai` | 5.1.2(i) | Data sent to a third-party AI service, which needs disclosure and explicit permission. |
| `restore-purchases`, `subscription-links`, `external-payments` | 3.1.1, 3.1.2 | In-app purchases without Restore, subscriptions without Terms and privacy links, third-party payment SDKs. |
| `private-api`, `downloaded-code` | 2.5.1, 2.5.2 | Private APIs and runtime code loading. |
| `private-api.framework`, `private-api.symbol`, `private-api.selector`, `private-api.string` | 2.5.1 | With `--binary`: a built app, or a framework it ships, that links a private framework, imports a private function or class, uses a private method's selector, or names a private API in a string. See [Built apps](#built-apps). |
| `placeholder`, `local-server` | 2.1 | Lorem ipsum, and local or private server addresses outside `#if DEBUG`. |
| `background-mode.<mode>` | 2.5.4 | A background mode the code doesn't seem to use. |
| `arbitrary-loads` | ATS | `NSAllowsArbitraryLoads` turned on. |
| `web-wrapper` | 4.2 | An app that's little more than a web view. |
| `mac-sandbox` | 2.4.5 | A Mac app without App Sandbox. |
| `metadata-other-platform`, `metadata-placeholder`, `metadata-beta`, `metadata-price` | 2.3.10, 2.1, 2.2, 2.3.7 | Listing text that names Android or Google Play, has placeholder text, calls itself a beta, or puts a price in the name or subtitle. |
| `metadata-trademark` | 5.2.1, 2.3.7 | Apple's trademarks (iPhone, App Store, …) or other apps' and brands' names in the name, subtitle or keywords. |
| `uiwebview` | ITMS-90809 | UIWebView, which App Store Connect turns away. |
| `app-store-icon` | ITMS-90717 | No 1024 by 1024 App Store icon in the `AppIcon` set, or one with transparent pixels. |
| `export-compliance` | Export compliance | No `ITSAppUsesNonExemptEncryption`, so every build waits for the encryption question. |
| `privacy-policy-in-app` | 5.1.1(i) | No link to a privacy policy inside the app. |
| `privacy-manifest-collected-data`, `privacy-manifest-tracking` | Privacy manifest | A manifest without `NSPrivacyCollectedDataTypes`, tracking without `NSPrivacyTracking`, or tracking with no `NSPrivacyTrackingDomains`. |
| `sdk-privacy-manifest` | ITMS-91061 | A copy of an SDK on Apple's list (in a `.framework` or `.xcframework`) with no privacy manifest. SDKs from Swift Package Manager or CocoaPods are listed as passed, as a reminder to keep them current. |
| `ugc-moderation` | 1.2 | Posting, comments or chat with no sign of a way to report content or block users. |
| `kids-third-party` | 1.3 | A Kids Category app (from `app_info.json`) with third-party ads or analytics. |
| `ipad-orientations`, `ipad-screenshots` | iPad multitasking, Screenshots | An iPad app that supports only some orientations without `UIRequiresFullScreen`, or has no iPad screenshots. |
| `iphone-duo-screenshots` | Screenshots | iPhone screenshots with no iPhone Duo set (`APP_IPHONE_DUO`). A warning now; from April 1, 2027 iPhone apps need one, and it becomes a likely rejection. |
| `review-notes`, `demo-account` | 2.3.1, 2.1 | No notes for App Review in `review_information/notes.txt`, or an app with a sign-in whose notes don't mention a demo account. |
| `product-ids` | 2.1 | Products in `metadata/subscriptions` or `in_app_purchases` that the code never names, or product IDs in the code that the listing doesn't have. |
| `connect-<area>` | App Store Connect | What `appbird check` found, when there's an API key. |

Test folders (names ending in `Tests`), `Pods`, `Carthage`, `DerivedData`, `.build`, `SourcePackages` and comments are skipped. Without an API key the screenshot rules read `metadata/screenshots/`; with one, `check` covers screenshots from App Store Connect instead.

**Reports.** `--report` writes the results to a file, in the format its extension names: `.md` (Markdown), `.html` (a page you can open or print) or `.pdf`. Repeat it for more than one:

```sh
appbird preflight --report preflight.md --report preflight.html --report preflight.pdf
```

The HTML and PDF reports show the app's own icon (the largest image in its `AppIcon` asset catalog set) and name (from `metadata/en-US/name.txt`, else the Info.plist display name), App Store Connect's version and build when it was checked, and a Passed section. Their summary cards link to each section. In GitHub Actions, the Markdown report also goes into the job summary.

[![A preflight report in HTML: likely rejections, findings worth a look, what passed and what was ignored, each citing its App Review guideline](examples/preflight-report.png)](examples/preflight-report.html)

A sample report in each format, for a made-up journal app: [Markdown](examples/preflight-report.md), [HTML](examples/preflight-report.html) (download it to open it in a browser) and [PDF](examples/preflight-report.pdf).

**False positives.** A scan of the code can be wrong. Tell preflight to skip a finding in `appbird.json`, with the finding's `rule`, optionally a `file` (a pattern like `Sources/Legacy/*.swift`, or a folder ending in `/`), and the `reason`:

```json
{
  "bundle_id": "com.example.myapp",
  "preflight": {
    "ignore": [
      {"rule": "account-deletion", "reason": "Accounts are created and deleted on our website; App Review accepted this in 1.2."},
      {"rule": "privacy-manifest.*", "file": "Vendor/", "reason": "The vendor SDK ships its own manifest."}
    ]
  }
}
```

Ignored findings don't fail the run. They still show in every report, with their reason, so a reader can see what was set aside and why. An ignore entry that matches nothing is listed so you can remove it.

### Built apps

The source scan only sees code you have. A closed-source SDK that ships as a compiled `.framework` or `.xcframework` can still call a private API, and App Review rejects the whole app for it. `--binary` reads a built app too:

```sh
appbird preflight --binary build/Journal.ipa
appbird preflight build/Journal.xcarchive        # a built app as the argument works the same
```

It takes an `.ipa`, an `.app`, an `.xcarchive` (the app in `Products/Applications`) or a single Mach-O file, and reads every executable in it: the app, its frameworks and libraries, and its extensions. For each one it checks the libraries it links, the functions and classes it imports, its Objective-C selector names and its C strings. It never runs, re-signs or changes the app, and needs no tools from Xcode.

- `private-api.framework` (likely rejection): links anything in `PrivateFrameworks`, or a private library like `libMobileGestalt`.
- `private-api.symbol` (likely rejection): imports a known private function (`MGCopyAnswer`, `UIGetScreenImage`, CoreTelephony and SpringBoardServices calls, …) or a private class (`LSApplicationWorkspace`, …).
- `private-api.selector` (worth a look): a selector name that matches a known private method. Your own classes may define a method with the same name, so it's a warning.
- `private-api.string` (worth a look): a private class name or a `PrivateFrameworks` path in a string, which usually means it's looked up at runtime.

Each finding names the binary, like `Journal.app/Frameworks/AdKit.framework/AdKit`, and says when it's a framework you ship, so you know which SDK to update or ask about. To set one aside, ignore it by rule and file, like `{"rule": "private-api.*", "file": "Journal.app/Frameworks/AdKit.framework/", "reason": "…"}`. The lists of private APIs are hand-picked from ones App Review is known to reject, so a clean scan isn't a promise. Scan the build you upload (Release, not Debug).

## Files

```
appbird.json
metadata/
├── copyright.txt                      © 2026 Example LLC
├── eula.txt                           custom EULA text (only updates one that exists)
├── app_info.json                      categories, age rating, content rights (see below)
├── review_information/
│   └── notes.txt                      App Review notes
├── en-US/
│   ├── name.txt                       30 characters
│   ├── subtitle.txt                   30
│   ├── privacy_url.txt
│   ├── privacy_choices_url.txt
│   ├── description.txt                4000
│   ├── keywords.txt                   100, comma separated
│   ├── promotional_text.txt           170, can change any time
│   ├── release_notes.txt              "What's New", 4000
│   ├── support_url.txt
│   └── marketing_url.txt
├── de-DE/ …
├── subscriptions/
│   └── com.example.premium.annual/
│       ├── review_note.txt
│       └── en-US/
│           ├── name.txt               35
│           └── description.txt        55
├── subscription_groups/
│   └── Premium/                       the group's reference name
│       └── en-US/
│           ├── name.txt
│           └── custom_app_name.txt
├── in_app_purchases/                  consumables, non-consumables, non-renewing subscriptions
│   └── com.example.coins.100/
│       ├── review_note.txt
│       └── en-US/
│           ├── name.txt               35
│           └── description.txt        55
├── testflight/                        see TestFlight
│   └── en-US/
│       ├── what_to_test.txt           "What to Test" for the newest build, 4000
│       ├── description.txt            beta app description, 4000
│       ├── feedback_email.txt
│       ├── marketing_url.txt
│       └── privacy_url.txt
├── screenshots/ previews/ creative_assets/   see Media
```

Rules:

- **A missing file isn't managed.** App Bird leaves that field alone in App Store Connect.
- **An empty file clears the field** (for fields Apple lets you clear, such as the marketing URL).
- **A locale folder that App Store Connect doesn't have yet is added** when you push. A new locale needs at least `name.txt`.
- **Locales in App Store Connect but not in the repo are left alone.** App Bird never deletes one.
- Trailing whitespace and the final newline are ignored, so editors can't create false diffs.
- Folder names are App Store Connect's listing locales: `en-US`, `de-DE`, `fr-FR`, `it`, `ja`, `pt-BR`, `es-ES`, `es-MX` (Latin America), `zh-Hant`, and so on.
- Review contact details (name, phone, email) and demo account credentials stay in App Store Connect on purpose, so they never land in a repo.
- Subscriptions and in-app purchases must already exist in App Store Connect. App Bird keeps their text in sync but doesn't create products or set prices.
- Product text is versioned. Since App Store Connect API 4.4.1, the names and descriptions of subscriptions, subscription groups and in-app purchases live on a version that goes to App Review as one unit. `pull` and `diff` read the newest version. `push` edits it while it's still a draft; once it has been reviewed, `push` starts a new draft (Apple copies the current text into it) and writes there. While a version is waiting for or in App Review, its text changes are listed as waiting. App Bird never adds a draft to a review submission: it goes to App Review when you submit in App Store Connect.

### app_info.json

The App Info settings that aren't per-locale text live in one JSON file. Every key is optional, and a missing key isn't managed:

```json
{
  "primary_category": "GAMES",
  "primary_subcategory_one": "GAMES_PUZZLE",
  "secondary_category": "EDUCATION",
  "content_rights": "DOES_NOT_USE_THIRD_PARTY_CONTENT",
  "age_rating": {
    "violenceCartoonOrFantasy": "INFREQUENT",
    "gambling": false,
    "lootBox": false
  }
}
```

- **Categories** take App Store Connect's category IDs (`PRODUCTIVITY`, `GAMES_PUZZLE`, …). `null` clears a secondary category. There are also `primary_subcategory_two`, `secondary_subcategory_one` and `secondary_subcategory_two` for games and stickers.
- **`age_rating`** holds Apple's age rating questionnaire, using the attribute names and values of the API's `ageRatingDeclarations`. App Bird sends what you write as is, so questions Apple adds later work without an App Bird update. Only the attributes you list are compared. `appbird pull` writes every attribute Apple returns, which is the easiest way to start.
- **`content_rights`** is `DOES_NOT_USE_THIRD_PARTY_CONTENT` or `USES_THIRD_PARTY_CONTENT`.

Categories and the age rating change only while a version is being prepared. Content rights can change at any time.

## TestFlight

`metadata/testflight/<locale>/` holds what testers see in TestFlight. A text `push` writes it along with the rest of the listing, and `diff` shows it. TestFlight text can change at any time, so it doesn't wait for an editable App Store version.

- **`what_to_test.txt`** is the "What to Test" note. It belongs to one build, so App Bird writes it to the **newest build** on the config's platform (the most recently uploaded one that hasn't expired). `diff` names the build, for example `TestFlight build 1.3 (52)`. `--app-version 1.3` picks the newest build of version 1.3 (it picks the App Store version too, so that version has to exist in App Store Connect), and `--build 52` picks build 52 of any version.
- **`description.txt`, `feedback_email.txt`, `marketing_url.txt` and `privacy_url.txt`** are the app's TestFlight test information (the beta app description, the address tester feedback goes to, and the links). They belong to the app, not to a build, so every build and platform shares them.

A typical release: upload the build, update `what_to_test.txt` in a pull request, then `appbird push` once the build shows up in App Store Connect. If the new build isn't there yet, `diff` still names the previous one, so check the build number before you push. Each new build starts with no notes, so the first `push` after an upload writes them to it. When there's no build at all, `diff` lists the notes as waiting.

`pull` writes the newest build's notes and the test information (empty URLs are skipped). Beta App Review contact details and test groups stay in App Store Connect, and App Bird never submits a build to Beta App Review or adds it to a group.

## Media

Screenshots, app preview videos and creative assets (the product page header and search results art introduced with iOS 27) live in their own folders and only move with `appbird media`. A text `push` never touches them.

```
metadata/
├── screenshots/
│   └── en-US/
│       ├── APP_IPHONE_67/            one folder per display type
│       │   ├── 01-journal.png        uploaded in file name order, up to 10
│       │   └── 02-map.png
│       ├── APP_IPAD_PRO_3GEN_129/
│       └── APP_IPHONE_DUO/
├── previews/
│   └── en-US/
│       └── IPHONE_67/
│           └── 01-tour.mov           up to 3
└── creative_assets/
    ├── header.png                    every locale (3840×1646 or 5244×2950, no alpha)
    ├── search_results.png            every locale (3:2, or 5244×2950)
    └── de-DE/
        └── search_results.png        overrides the default for one locale
```

How syncing works:

- **Screenshots and previews** are matched by MD5 checksum (Apple keeps one per file). An unchanged file is never uploaded again, even if you rename it. When a set differs, App Bird uploads the new files, removes the ones you deleted, and puts the set in your file order. A display type folder you don't have is left alone. Apple only accepts these on a version you're preparing.
- **Creative assets** go into the app's Asset Library once (named `appbird-<md5>`) and are placed on each locale's product page. A changed file gets a new placement, and the old placement is removed. Apple reviews creative assets on their own. App Bird places them but doesn't submit them, so submit them from App Store Connect › Asset Library.
- Folder names are Apple's API values (`APP_IPHONE_67` is the 6.9" and 6.7" iPhone, `APP_IPAD_PRO_3GEN_129` the 13" iPad). iPhone Duo screenshots go in `APP_IPHONE_DUO` (app previews in `IPHONE_DUO`). Apple's published API reference doesn't list them yet, but App Store Connect accepts them, and from April 1, 2027 iPhone apps need an iPhone Duo set.
- `appbird media diff` shows exactly what would be uploaded and removed. Run it before every `media push`.
- **`appbird media pull`** downloads the version's screenshots and previews into these folders, named `01-…`, `02-…` in App Store Connect's order. A set that already matches is left alone; one that differs is replaced. Apple re-encodes everything it stores, so these aren't your original files: pull records which upload each download stands for in `.appbird-sources.json` in the set's folder, so `media diff` right after a pull is clean. Commit that file with the images. Edit a pulled file and it counts as a new upload. Creative assets can't be pulled yet.

## In CI

[`examples/app-store-metadata.yml`](examples/app-store-metadata.yml) validates and diffs every pull request that touches `metadata/`, and pushes only when you run it by hand. Add `ASC_KEY_ID`, `ASC_ISSUER_ID` and `ASC_PRIVATE_KEY` as repository secrets. On a public repo, a pull request from a fork can't read secrets, so it only gets the offline validation. `appbird preflight` needs no secrets either, so it can run on every pull request; with the secrets set it also includes `check`'s results.

## Development

```sh
go test ./...
```

The tests run the whole CLI against a fake App Store Connect server and a throwaway key, so they need no network and no Apple account. To release, push a tag such as `v0.1.0`. The release workflow builds the binaries and publishes them with checksums. Endpoints follow Apple's [OpenAPI specification](https://developer.apple.com/sample-code/app-store-connect/app-store-connect-openapi-specification.zip) (4.6).

## License

MIT. Made by [Tweeting Birds](https://tweetingbirds.com).
