# Grok Work for iOS

Native iOS 26 client for a public HTTPS grokwork host. The phone signs in with a `gl_` login token, stores it in the Keychain, and talks to the planned JSON user API in [`docs/user-api.md`](../docs/user-api.md).

The Go backend on `main` does not serve `/api/user` yet. Keep this client pointed at those routes. A separate change is expected to add the JSON user API and APNs.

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

Account link/unlink and login-token mint/revoke stay on the web.

## What still needs the real host

- `/api/user` JSON routes and `gl_` Bearer auth
- APNs key, team id, and bundle id on the grokwork host
- Device token registration and Live Activity push while the app is backgrounded
- End-to-end checks as viewer, member, and admin on the public HTTPS URL
