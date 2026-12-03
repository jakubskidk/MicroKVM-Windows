# Changelog

## 0.2.0-beta.10

- The Receiver resumes listening after wake or unlock. Optional startup launches the Receiver in the tray after Windows sign-in.
- Optional quick reconnect reuses the saved device pairing for up to 12 hours after a successful Authenticator code.
- Hold F12 for a monitor input picker. A third input can be configured for viewing without forwarding keyboard or mouse to a third device.
- Brief on-screen indicators show a switch between Controller and Receiver.

## 0.2.0-beta.9

- Show two reconnection steps after sleep. When Windows reports a user wake, the Receiver's visible widget opens the reconnect screen.

## 0.2.0-beta.8

- Confirmed the connection on both PCs and highlighted where to press F12 in the final setup step.
- Reduced the always-on-top widget to a 156 × 40 icon strip with status, Open, Disconnect and Tray.

## 0.2.0-beta.7

- Applied a dark graphite and blue theme to setup, the session window, the widget and monitor input help. Windows High Contrast retains its own palette.
- Updated the README connection diagram guide and refreshed the six-step setup screenshots.

## 0.2.0-beta.6

- Replaced framed panels with a flat graphite and evergreen interface and increased the icon-to-label gap.
- Added an independent monitor input help window with a read-only DDC/CI query for the active inputs and decimal codes.
- Applied three network audit fixes covering wrong-peer admission, emergency revocation and concurrent use of one Windows profile.

## 0.2.0-beta.5

- Added a six-step setup flow with role-specific instructions and status text in light and dark themes.
- Added a compact, movable always-on-top widget with Open, Disconnect and Tray actions.
- Added an icon and a right-click menu in the Windows notification area. The Receiver keeps its live-control indicator visible.
- Embedded selected Kenney Game Icons under CC0 1.0 and included the license notice in the Windows package.

## 0.2.0-beta.4

- The Receiver displays the Authenticator QR and confirms the scan locally. The first six-digit code is entered on the Controller and completes enrollment.
- Added a unique Authenticator entry label and distinct messages for a rejected code, a temporary rate limit and a Receiver storage failure.

## 0.2.0-beta.3

- Added confirmation in both directions after the Receiver approves pairing, with a separate 90-second approval window.
- Added messages for listening, TCP connection, TLS, pattern verification, approval and saving the paired device.
- Install the same build on both computers for new pairings. Saved v2 pairings are compatible.

## 0.2.0-beta.2

- Replaced manually entered certificate fingerprints with a six-block matching pattern, OPAQUE verification and local approval on the Receiver.
- Preserved existing v2 pairings. The new wizard runs for a new or reset pairing.
- Updated the SBOM and third-party notices to cover the modules linked into the executable.

## 0.2.0-beta.1

- Added independent device certificates, in-person fingerprint confirmation, and mandatory RFC 6238 authorization over mutual TLS 1.3.
- Added DPAPI settings, TPM-backed ECDSA support, durable replay tracking, limited connection capacity, and strict frame validation.
- Added a native setup wizard, local session and remote-control status, tray icon, compact widget, and emergency disconnect on both roles.
- Preserved the Controller-to-Receiver workflow and DDC/CI restore path. Added configurable Controller input values.
- Added Windows tests, fuzzing, scans, GitHub Actions, and a reproducible Windows x64 build script.
- Moving from v0.1 requires fresh pairing and Authenticator enrollment on both computers.

## 0.1

- Imported the original Windows prototype with Go source, fixed DisplayPort/HDMI switching, and an initial TLS transport.
