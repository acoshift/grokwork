# Grok Work for iOS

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
