# ent for Android

A native Android app for following and steering Claude sessions in ent sandboxes: the Android counterpart of `apps/ios`, with the same screens, the same words and the same behavior. Kotlin and Jetpack Compose, no web views for app UI.

## What it does

It matches the iOS app feature for feature (see `apps/ios/README.md` for the full list):

- **Sign in** to any ent server with the same device flow as `ent login`: the app shows a sign-in code, Copy Code copies it and opens the server's `/device` page in a Custom Tab, and the app receives an `ent_` API token that it keeps in EncryptedSharedPreferences backed by the Android Keystore. An API token can be pasted instead. Signing out revokes the token on the server.
- **Sessions inbox** grouped into Needs you, Working and Recent, with search, unread dots, pull to refresh, swipe to archive, a badge on the tab, and sub-sessions folded into their parent.
- **Live transcript** that opens from a disk cache and streams over server-sent events, with collapsible tool runs, Markdown, code and images.
- **Steer**: send (queued while Claude works, or long-press Send to interrupt), cancel, retry or Send Now queued messages, interrupt, switch model, share read-only, archive, restore, delete, and start new sessions.
- **Answer what needs you**: app connect and payment requests, Claude's questions, permission prompts and sign-in requests.
- **Dictate** with Android's speech recognizer (on the device when the phone offers it) and **attach photos** with the system photo picker.
- **Sandboxes**, **templates**, **routines and reminders**, and **Settings**, including pages that the server's extensions add (such as Billing).
- **Alerts**: optional notifications when a session that was working needs you or finishes, checked in the background by WorkManager.

The colors are the desktop app's, the dashboard's and the iOS app's (`ui/Theme.kt`): warm grey pages, near-black (in dark mode near-white) buttons for the main action, and the same greens, ambers and reds for status. Navigation follows the iOS app: four tabs, each with its own stack of screens, large titles that collapse as you scroll, inset grouped lists, and sheets for creating things.

## Layout

```text
apps/android/
  app/src/main/java/com/askrike/ent/
    kit/        the port of EntKit: models, API client, SSE parser, live feeds, stores, cache, credentials, demo server
    ui/         Compose screens: Theme, shared Components, Router and the tab shell, then one package per area
      sessions/ sandboxes/ session/ newsession/ routines/ settings/ signin/
    MainActivity.kt, EntApplication.kt, Alerts.kt
  app/src/test/ unit tests ported from EntKit's, with the same fixtures
```

`kit` has no UI in it beyond Compose state (`mutableStateOf`), the counterpart of EntKit's `@Observable` models, so screens recompose when the account changes.

## Build and test

You need JDK 17 and the Android SDK (platform 35, build tools 35). With `ANDROID_HOME` set, or `sdk.dir` in `local.properties`:

```sh
cd apps/android
./gradlew testDebugUnitTest     # unit tests
./gradlew assembleDebug         # app/build/outputs/apk/debug/app-debug.apk
./gradlew assembleRelease       # minified; signed with the debug key until you add your own
```

Install on a phone or emulator with `adb install -r app/build/outputs/apk/debug/app-debug.apk`.

### Demo mode

Like the iOS app's `-demo` launch argument, the `demo` extra runs the app against `DemoTransport`, a canned server inside the app with sessions that need answers, a working session, sandboxes, routines, a 1,750-event transcript and a Billing extension page, so no server or credentials are needed:

```sh
adb shell am start -n com.askrike.ent/.MainActivity --ez demo true
adb shell am start -n com.askrike.ent/.MainActivity --ez demo-signed-out true
```

Demo mode lasts until the app's process ends (`adb shell am force-stop com.askrike.ent`).

### Testing against a real server

Debug builds also accept a server and an API token at launch, skipping the device flow and `/me`, so a token scoped to a sandbox (such as `ENT_SANDBOX_TOKEN` inside an ent sandbox) can drive the app in tests. Release builds ignore these extras:

```sh
adb shell am start -n com.askrike.ent/.MainActivity --es server "$ENT_URL" --es token "$ENT_SANDBOX_TOKEN"
```

A sandbox token only reaches the sandboxes it created, so the app shows the live connection as offline and routines and Settings stay empty; sessions, their live transcripts, sending messages and sandboxes work.

### Links

`ent://sandboxes/<sandbox>/sessions/<id>` opens a session, like the iOS app's URL scheme:

```sh
adb shell am start -a android.intent.action.VIEW -d "ent://sandboxes/web-app/sessions/abc123"
```
