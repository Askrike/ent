# ent for iOS

A native iPhone and iPad app for following and steering Claude sessions in ent sandboxes. SwiftUI for screens, UIKit for the long streaming transcript, no web views for app UI and no third-party dependencies.

## What it does

- **Sign in** to ent.garden, the hosted ent, with one tap on Continue with ent.garden, or to your own server under Use your own server (the app opens there if that is where you signed in last), with the same device flow as `ent login`: the app shows a sign-in code first, then Copy Code and Open Sign-In Page copies it and opens the server's `/device` page in an `ASWebAuthenticationSession`, where you sign in, paste the code and approve, and the app receives a `ent_` API token that it keeps in the Keychain. An API token can be pasted instead. Signing out revokes the token on the server.
- **Sessions inbox**: every session across your sandboxes, grouped into Needs you, Working and Recent, with search, unread dots, pull to refresh, swipe to archive and a badge on the tab for sessions that need you. Sub-sessions fold into their parent as `+N`.
- **Live transcript**: opens instantly from a disk cache, then streams the session over server-sent events. Tool calls collapse into one expandable row per run of steps, each step opens its input and result. Markdown, code, links and images are rendered natively.
- **Dictate**: the mic in the composer and in New Session turns speech into text with Apple's `SpeechAnalyzer` and `SpeechTranscriber`, entirely on the device, writing words into the field as you speak. Tap it again to stop. The first use in a language downloads Apple's speech model for it.
- **Attach photos**: the photo button in the composer uploads up to 6 pictures to the sandbox (as JPEG, like the dashboard's attachments) and adds their paths to the message; a failed upload shows why with Retry.
- **Steer**: send messages (queued while Claude works, or long-press Send to interrupt), cancel, retry or Send Now queued messages, shown as one-line pills like the desktop app's in the order the server delivers them, tagged CLI, API, Slack, routine or reminder, and saying under one why ent cannot deliver it (no room, or a billing refusal with its Open billing link) (Send Now interrupts Claude to deliver one at once, whether it was sent from the phone or came from elsewhere), interrupt Claude, switch the session's model, share it read-only (publicly or with people on the server), archive, restore or delete it, and start a new session in any sandbox, folder and model.
- **Answer what needs you**: requests to connect an app (Connect opens the server's connect page in the browser, or Not Now) and to pay for a step (Open Payment Page, I’ve Paid or Decline), Claude's multiple-choice questions, permission prompts (Bash, edits, plan approval and so on, including free-text answers) and sign-in requests, where you can use a saved login, fill in the fields Claude asked for (a username and password with iOS Password AutoFill, or a PIN, customer number and the like), open the sandbox desktop, or say Not Now.
- **Sandboxes**: a list in the desktop app's and dashboard's layout, with how many are running and the CPUs and memory in use, and each running sandbox's CPU (with a one-hour line) and memory; sandboxes other people shared with you listed under Shared with you with who shared them and whether you can use or only view them, their page saying what you can do there, hiding what you can't, and Leave; create one (name and size, or from a template, optionally clean, with none of your credentials), start, stop, restart, rename, fork, save as a template and delete; the last hour of CPU and memory as graphs, and disk, at the top of the sandbox; its details and up to 8 of its sessions (Show All for the rest); and its ports, which open as private preview links in Safari View Controller or can be made public, shared and unshared, and can get a public TCP address (shown as Public TCP under the port, with Copy) for game servers, databases and other non-HTTP services when the server offers one. Terminal and desktop open in the browser. When the server refuses a start or create (for example on ent.cloud when credit is used up), the message shows with the server's link, such as Open billing, as a button.
- **Templates**: start a sandbox from any ready template with New Sandbox, or delete one.
- **Routines and reminders**: routines and Claude's one-time reminders listed apart, as on the desktop and in the dashboard (upcoming reminders by time, the ones that already ran folded under N finished reminders), each with its state with their schedule, next run and last result; each routine's runs with their summaries, opening the run's session; Run now, pause and resume, delete, and create a routine (once, daily, weekdays, weekly or every few hours; in a sandbox, a fresh fork, a template, or by messaging an existing session). Webhooks, retries and several triggers per routine are edited in the dashboard.
- **Settings** (your own, not the server's): Claude accounts with their usage limits and which one is in use (tap to switch, drag to reorder), Switch accounts automatically with the last switch and why, the default model for new sessions, the default auto-stop for your sandboxes, environment variables for every sandbox, Git identity, connected apps (sign in again or disconnect; connect more in the dashboard), saved logins (see which sandboxes use them, delete; add and edit in the dashboard), GitHub connection, and light, dark or system appearance, with Search settings at the top that finds a setting by its name or the words people use for it (the dashboard's keywords, and those an extension gives its pages). Pages that the server's extensions add to Settings (such as Billing on ent.cloud) open as native screens drawn from the page's sections: Markdown text, stats, tables, choices such as plans, fields and buttons, with pull to refresh; a button that opens a link, such as a checkout page, opens it in Safari and the page reloads when you come back.
- **Alerts**: optional local notifications when a session that was working needs you or finishes, from Background App Refresh (see Notifications below for push).

The app uses the desktop app's and the dashboard's colors: warm grey pages, near-black (in dark mode near-white) buttons for the main action, and the same greens, ambers and reds for status (`Ent/Theme.swift`). Lists, buttons and navigation stay native iOS controls.

This matches the desktop app (`apps/desktop`) feature for feature, except its command palette and keyboard shortcuts, and the terminal and live desktop view, which on a phone open the dashboard's terminal and desktop in the browser. Admin features (users, workers, quotas, tokens, org settings) stay in the web dashboard.

## Layout

```text
apps/ios/
  project.yml          XcodeGen spec; the .xcodeproj is generated, never edited or committed
  Ent/                 the app target: SwiftUI screens, the UIKit transcript, background refresh
  EntUITests/          UI tests that drive the app in demo mode and save screenshots
  EntKit/              Swift package with everything that is not UI
    Sources/EntKit/    models, API client, SSE parser, live feeds, transcript log, stores (view models), cache, Keychain
    Tests/EntKitTests/ unit tests, plus live tests against a real server
  scripts/
    test-linux.sh      builds and tests EntKit with the Swift toolchain on Linux
    mac-build.sh       generates the project, builds, runs unit and UI tests and saves screenshots on a Mac
```

EntKit holds the networking, models and view-model logic (`Account`, `SessionModel`, `SignInModel`, `NewSessionModel`, `AppModel`, all `@Observable` and `@MainActor`), so it can be built and tested without Xcode. The app target is a thin layer of views on top.

## Build and test

### Linux (no Xcode)

Install Swift 6.0 or newer from <https://www.swift.org/install/linux/>, then:

```sh
apps/ios/scripts/test-linux.sh
```

Live tests run against a real server when you set its URL and a token. They only read, except the device-flow test, which creates a sign-in code that expires unused:

```sh
ENT_LIVE_URL=https://ent.example.com ENT_LIVE_TOKEN=ent_… apps/ios/scripts/test-linux.sh --live
```

Add `ENT_LIVE_E2E=1` to also run the end-to-end test: it creates a small sandbox, starts a Haiku session through `NewSessionModel`, follows it live through `SessionModel` until Claude answers, sends a follow-up and waits for the reply, then archives and deletes the session and deletes the sandbox. It also checks that a refused create explains itself without leaving a sandbox behind, and adds and removes an environment variable. `ENT_LIVE_PREFIX` sets the test sandbox's name prefix (default `ios-e2e`), and `ENT_LIVE_MEMORY_MB=2048` makes it a custom 2 vCPU sandbox with that much memory when the server has no room for a small one. With `ENT_LIVE_E2E=1` it also signs in with a device code approved by the live token, checks the new token works, signs out and checks the token was revoked. `ENT_LIVE_ANON_URL=ent.example.com` alone checks, without signing in, that the sign-in screen finds that server from what people type (a bare host, a pasted dashboard link).

Billing tests run against a server with the ent.cloud billing extension, such as a private test instance with a fake SolvaPay (never production): `ENT_BILLING_URL` with `ENT_BILLING_MEMBER_TOKEN` (a member with credit and no billing email yet) checks size prices and the server's default size, the Billing page's sections, field checks, saving the email and that choosing a plan opens checkout; `ENT_BILLING_BROKE_TOKEN` (a member whose credit is used up) checks that a refused create explains itself with an Open billing link that opens the Billing page in the app; `ENT_BILLING_SUSPENDED_TOKEN` checks that a suspended account's token is refused.

### Mac

On any Mac with Xcode 26 or newer (the app needs iOS 26):

```sh
apps/ios/scripts/mac-build.sh
```

It installs XcodeGen with Homebrew if needed, generates `Ent.xcodeproj`, runs the EntKit tests on macOS, builds the app for the iOS Simulator in Release, and runs the UI tests on the newest iPhone Pro simulator (set `SIMULATOR=<udid>` to pick another) in light mode, dark mode and at the largest accessibility text size. Screenshots of every main screen land in `apps/ios/screenshots/{light,dark,large-type}/`, and the result bundles in `apps/ios/build/` hold the launch-time and scroll-hitch metrics.

The UI tests and screenshots use demo mode (`-demo` launch argument): the app runs against `DemoTransport`, a canned server inside EntKit with sessions that need answers, a working session, sandboxes and a 1,750-event transcript, so no server or credentials are needed. `-demo-signed-out` starts at the sign-in screen; add `-lastServer <server>` to start it as if you last signed in there. Demo mode also serves an extension page, Billing, in Settings.

To work in Xcode: `cd apps/ios && xcodegen generate && open Ent.xcodeproj`.

## Run it on your own iPhone

ent is not in the App Store or TestFlight yet. Until it is, you can build it on a Mac and install it on your own iPhone over a cable, signed with your own Apple Account. A free one is enough.

Know the limits before you start:

- **A Mac with Xcode is required.** Xcode is about 15 GB from the App Store, and recent versions need a recent macOS (Xcode 27 needs macOS 26.6 or newer). The app needs iOS 26 or newer on the phone.
- **With a free Apple Account the app stops opening after 7 days.** Run the script again to renew it; your sign-in and settings are kept. A paid Apple Developer Program membership (99 USD a year) makes it last a year.
- **A free Apple Account can sign at most 3 apps at a time**, and only for devices you connect to your Mac.
- The app is signed under a bundle ID made from your team (`dev.ent.personal.<team>`), not `com.askrike.ent`, so it sits apart from any TestFlight or App Store copy.
- Push notifications are not available this way. The optional local alerts from Background App Refresh still work.

### Once per Mac and iPhone

1. Install Xcode from the App Store, open it once and let it install its components. Then run `sudo xcode-select -s /Applications/Xcode.app` and `sudo xcodebuild -license accept`.
2. In Xcode › Settings › Accounts, add your Apple Account. Select it, click Manage Certificates…, then + › Apple Development.
3. Connect the iPhone with a USB cable that carries data, unlock it and tap Trust.
4. On the iPhone, open Settings › Privacy & Security › Developer Mode, turn it on and restart. After the restart, unlock it and tap Turn On. (Developer Mode is listed only after the iPhone has been connected to a Mac with Xcode.)

### Every install, and every 7 days

```sh
apps/ios/scripts/install-on-iphone.sh
```

It checks each step above and says what is missing, finds your team from your Apple Development certificate and the connected iPhone, builds ent in Release, installs it and opens it. `TEAM_ID`, `DEVICE` (a name or UDID) and `BUNDLE_ID` override what it finds.

The first time:

- macOS asks for the "login" keychain password so that `codesign` can use your new certificate. Type your Mac login password and click Always Allow. If it is refused or you clicked Deny, run `security set-key-partition-list -S apple-tool:,apple:,codesign: -s ~/Library/Keychains/login.keychain-db` in Terminal, enter the same password, and run the script again.
- iOS will not open an app from a new developer until you trust it: Settings › General › VPN & Device Management › Apple Development: … › Trust.

A coding agent such as Claude Code can run the script for you and walk you through the manual steps: each failure says exactly what to do next.

## Performance

- **Cold start**: no work before the first frame beyond reading the Keychain item. The inbox renders from the JSON cache of the last session list (decoded off the main actor), then refreshes over the network; sandboxes, sessions and the profile load in parallel. Static `UILaunchScreen`, no storyboards.
- **Transcript**: a `UICollectionView` with a diffable data source and self-sizing list cells. Updates are diffed by event id and only changed rows are reconfigured; new rows append with a short animation while the view stays pinned to the bottom, and older history prepends without moving what you are reading. Markdown is parsed into attributed strings on a background task and cached per event, so the main thread only lays out text. Assistant text uses TextKit 2 (`UITextView(usingTextLayoutManager:)`), which lays out lazily. `CADisableMinimumFrameDurationOnPhone` unlocks 120 Hz on ProMotion iPhones.
- **Streaming**: SSE is parsed incrementally from raw bytes in a detached task; JSON decoding happens there too, and each network chunk becomes one batched update on the main actor. Measured in a release build on the Linux build VM: decoding and grouping a 1,750-event transcript takes about 40 ms, all off the main actor, and rebuilding its rows and diffing them against the previous rows about 1 ms. Transcripts over 300 events rebuild their rows on a background task too, so a live update costs the main thread only the diffable snapshot.
- **Memory**: the transcript log keeps at most 3,000 events, older ones load on demand; the disk cache keeps the last 400 events of the 40 most recent sessions; rendered strings are dropped when their rows leave the transcript.
- **Reconnect**: streams use a 45 s idle timeout (the server pings every 20 s) and back off with jitter from 0.5 s to 15 s. Going to the background closes the streams; coming back reconnects at once with `tail=120` and merges by event id, so only what is new crosses the network. The global event stream triggers a single refresh when it comes back, and per-sandbox session refreshes are debounced.
- **Networking**: `async`/`await` throughout. One `URLSession` for requests and one delegate-based session for streams; the same transport runs on iOS and on Linux, which is how the live tests exercise it.

## Notifications

The server sends Web Push today (`internal/server/push.go`, VAPID). Native iOS push needs APNs, which the server cannot do without admin setup, so the app ships with an interim and a design:

- **Now**: Background App Refresh polls `/api/v1/sessions` a few times an hour (iOS decides when) and posts a local notification when a session that was working needs you or has finished. Tapping it opens the session. It is opt-in in Settings.
- **For instant alerts**, three pieces are missing:
  1. An APNs auth key (`.p8`, key ID, team ID) for the app's bundle ID `com.askrike.ent`. It belongs to the Apple Developer account that publishes the app, so self-hosted servers cannot each hold it.
  2. A small push relay run by whoever publishes the app: it holds the key and accepts `{device token, title, body, session}` from ent servers, the way browser vendors relay Web Push. Servers would authenticate to it with a per-server secret issued on first registration.
  3. In the control plane, `POST /api/v1/push/apns` to store a device token per user (next to the Web Push subscriptions), and a branch in `notifySession` that sends to the relay for those tokens. The app side is `registerForRemoteNotifications`, the `aps-environment` entitlement and posting the token to that endpoint; the notification payload should carry `sandboxId` and `sessionId` in `userInfo`, which the app already routes.

## Signing and TestFlight

TestFlight needs a paid Apple Developer Program team; a free Personal Team cannot upload. One-time setup in the browser:

1. In App Store Connect › Users and Access › Integrations › App Store Connect API, create a Team key with the App Manager role. Download the `AuthKey_<KEY ID>.p8` (it can be downloaded only once) and note the key ID and the issuer ID.
2. In App Store Connect › Apps, create a new iOS app: name "ent", primary language English, bundle ID `com.askrike.ent` (if it is not listed yet, run the script below once: automatic signing registers it, then create the app and run the script again), SKU `ent-ios`.
3. Under the app's App Privacy, add a privacy policy URL and answer that the app collects no data: it keeps a server URL and token on the device and talks only to the ent server the person signs in to. `Ent/PrivacyInfo.xcprivacy` declares the same, plus the reasons for UserDefaults and file timestamp use.

Then, on a Mac with Xcode, every upload is one command:

```sh
TEAM_ID=XXXXXXXXXX ASC_KEY_ID=XXXXXXXXXX ASC_ISSUER_ID=xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx ASC_KEY_PATH=~/.appstoreconnect/private_keys/AuthKey_XXXXXXXXXX.p8 apps/ios/scripts/testflight.sh
```

It generates the project, archives a Release build signed for the team (creating certificates and profiles through the API key as needed), and uploads it. The build number is the UTC time (`BUILD_NUMBER` overrides it); the version is `MARKETING_VERSION` in `project.yml`. `DESTINATION=export` writes the `.ipa` to `apps/ios/build/release/export` instead of uploading.

After processing (5 to 15 minutes) the build shows in TestFlight. Internal testers (members of the App Store Connect team, up to 100) can install it at once; external testers need a public link or invitations and a short Beta App Review of the first build. For push later, enable the Push Notifications capability and create the APNs key described above.

## What is verified

EntKit is built and tested on Linux and macOS, including against the live server. The app target builds for devices and the iOS Simulator with Xcode 26, and `scripts/mac-build.sh` passes its UI tests in light mode, dark mode and at the largest accessibility text size. A signed Release build installs and runs on a physical iPhone with iOS 27.2 through `scripts/install-on-iphone.sh`, built with Xcode 27.3 under a free Personal Team. Not yet run: a TestFlight upload, which waits for the Apple Developer team. CI builds EntKit only, not the app target, so a change to the app's views needs a Mac build before it merges.
