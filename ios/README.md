# Grok Work for iOS (deprecated)

> **Deprecated since 2027-01-02.** Push notifications need a paid Apple Developer account, which this project does not have. Use the web app on the phone instead: open it in Safari and add it to the Home Screen. This code stays as it is and gets no new features. The server still answers it.

Native iOS 26 client for a public HTTPS grokwork host. The phone signs in with a `gl_` login token, stores it in the Keychain, and talks to the planned JSON user API in [`docs/user-api.md`](../docs/user-api.md).

The client calls `/api/user/v1` as documented in [`docs/user-api.md`](../docs/user-api.md). Those handlers are on `main`.

## Requirements

- Xcode 26 or later (this tree was generated with Xcode 27.2)
- iOS 26 deployment target
- A grokwork host with `webAuth` on and a minted `gl_` token from `/account/tokens`

## Open and build

```bash
cd ios
xcodegen generate
open GrokWork.xcodeproj
```

Simulator build:

```bash
xcodebuild -project ios/GrokWork.xcodeproj -scheme GrokWork \
  -destination 'platform=iOS Simulator,name=iPhone 26.5' \
  -configuration Debug build
```

Unit tests:

```bash
xcodebuild -project ios/GrokWork.xcodeproj -scheme GrokWork \
  -destination 'platform=iOS Simulator,name=iPhone 26.5' \
  test
```

To see the app with demo data, start the web preview with `GROKWORK_WEB_PREVIEW=1 GROKWORK_WEB_PREVIEW_AUTH=1` (see [`AGENTS.md`](../AGENTS.md)). It prints a login token. The app refuses HTTP, so put a local HTTPS proxy in front of it and add the proxy's certificate to the simulator with `xcrun simctl keychain <device> add-root-cert`.

## How the screens are laid out

- **Home** shows what waits on you, what is running, and the boards of all projects. The person button leads to Account, Spend, Worktrees, and Config.
- **Sessions**, **Projects**, **Inbox**, and **Search** are the other tabs. Each tab keeps its own path (`App/Router.swift`), so a link opens in the tab you are in and Back returns there.
- A session is a conversation. Its changes, case, and pull requests are the buttons above it, and the rest is under Details.
- Detail screens keep their actions in a bar at the bottom (`ActionBar`), and each action opens a sheet (`FormSheet`) that stays open with the reason when the host refuses. `Route.hasActionBar` lists these screens. On iPhone they hide the tab bar.
- Lists use `RecordRow`: a title, then states in color, then plain facts.
- An action without a sheet goes through `AppModel.send`, which shows a refusal as an alert. Do not drop its error with `try?`.

## Sign in

1. Enter the host's public HTTPS URL (`webPublicBaseURL`). HTTP is refused.
2. Paste or scan a `gl_` login token.
3. The token and URL stay in the Keychain. Sign out drops them and ends any Live Activity.

Account link/unlink and login-token mint/revoke open from the Account screen as the host's own pages, in a browser sheet inside the app. They need a web sign-in, not the app's `gl_` token: a stolen token that could mint tokens or attach a login would outlive its own revocation. The Account screen also saves or clears your Cursor API key.

Open screens refresh themselves while the app is in front. A session shows the reply as it is written. Viewed marks in a diff stay on the phone.

## What still needs the real host

- `/api/user/v1` JSON routes and `gl_` Bearer auth on the public host
- APNs key, team id, and bundle id on the grokwork host
- Device token registration and Live Activity push while the app is backgrounded
- End-to-end checks as viewer, member, and admin on the public HTTPS URL
