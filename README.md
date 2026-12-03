# MicroKVM

**One keyboard, one mouse and one monitor for two Windows PCs.**

Run MicroKVM on both PCs. Connect the keyboard and mouse to the **Controller**, then connect each PC to a separate input on the shared monitor. The **Receiver** is the PC you control from the Controller.

[Download for Windows x64](https://github.com/jakubskidk/MicroKVM-Windows/releases) · [Illustrated setup](SETUP.md) · [Find your monitor input codes](SETUP.md#find-the-monitor-input-codes) · [Reconnect after sleep](SETUP.md#reconnect-after-sleep)

![MicroKVM in a connected session, with the Controller active and the F12 switching shortcut](docs/screenshots/06-ready.png)

## How it works

```mermaid
flowchart LR
    KeyboardMouse["Keyboard and mouse"] --> Controller["Controller · Windows PC A"]
    Controller -->|"Display cable to input A"| Display["Shared monitor"]
    Receiver["Receiver · Windows PC B"] -->|"Display cable to input B"| Display
    Controller -->|"Keyboard and mouse over TLS on the LAN"| Receiver
```

The monitor receives video through its two physical display cables. MicroKVM uses DDC/CI to select the monitor input and sends keyboard, mouse and control messages between the paired PCs on the local network.

```mermaid
stateDiagram-v2
    direction LR
    state "Controller active" as Local
    state "Receiver active" as Remote
    state "Session ended" as Ended
    [*] --> Local: Connect with an Authenticator code
    Local --> Remote: F12 on the Controller
    Remote --> Local: F12 on the Controller
    Remote --> Ended: Ctrl+Alt+F12 or Disconnect
    Local --> Ended: Disconnect
```

Press **F12** on the Controller to switch the display and input together. Press **Ctrl+Alt+F12** or select **Disconnect** to end the session. If the display stays on the Receiver, select the Controller’s input in the monitor’s menu.

| What you need | Details |
| --- | --- |
| Two Windows computers | Windows 10 or 11 x64, running as ordinary interactive users |
| One compatible monitor | Enable DDC/CI and connect both computers. The defaults are DisplayPort 15 and HDMI 17. Enter other supported values during Controller setup. |
| A trusted LAN | Choose each computer’s direct LAN IPv4 address. The Controller connects to the Receiver on TCP 48762 under existing network policies. Ask IT before using MicroKVM on a corporate device or VPN. |
| An Authenticator app | Google Authenticator, Microsoft Authenticator or another RFC 6238 app. No cloud account is required. |

## Run MicroKVM

1. Under **Assets** on the release page, download `MicroKVM-<version>-Windows-x64.zip`. Use the same version on both PCs.
2. Extract the ZIP on both PCs. Open `MicroKVM.exe` from the extracted folder using your standard Windows account.
3. On each PC, choose its role and enter the LAN settings. On the Controller, also enter the two monitor input codes.
4. Generate the pairing pattern on the Receiver. Select the same blocks on the Controller, then approve the request on the Receiver.
5. Scan the QR on the Receiver with your phone’s Authenticator and confirm the scan on the Receiver. Enter the six-digit code on the Controller and select **Connect**.
6. When you see **Connected**, press **F12** on the Controller to switch to the Receiver. Press it again to return.

[Follow all six steps with screenshots.](SETUP.md)

If the Receiver goes to sleep, wake and unlock it. Its listener restarts automatically if it was listening. On the Controller select **Connect**. Enable **Allow Connect without a new code for 12 hours** in the Receiver menu to reconnect with the saved pair until the current Authenticator window expires. [Reconnect and startup instructions](SETUP.md#reconnect-after-sleep)

Hold **F12** for the monitor input picker. The optional third input is for viewing another source on the same display. MicroKVM switches keyboard and mouse between its two paired computers.

## Widget and tray

![Compact MicroKVM widget with a connection checkmark, Open, Disconnect and Tray icons](docs/screenshots/widget.png)

Select **Widget** to keep a compact status window above other windows. Select **Minimize to tray** to move MicroKVM to the Windows notification area by the clock. Right-click the tray icon to reopen the app, disconnect or manage pairing. The app uses a dark theme and respects Windows High Contrast. [Kenney Game Icons, CC0 1.0](https://kenney.nl/assets/game-icons)

## Security and release status

MicroKVM runs as a portable app under a standard Windows user account. Certificate pinning and TLS 1.3 authenticate the paired devices. A fresh Authenticator code is required by default. Optional quick reconnect still verifies both certificates in a fresh TLS connection and expires 12 hours after the last accepted code. An authorized Controller can perform actions available to the Receiver’s signed-in user.

The current Windows x64 beta is unsigned. Windows may show a SmartScreen warning. See the [audit](AUDIT_REPORT.md), [network review](NETWORK_AUDIT.md), [threat model](THREAT_MODEL.md) and [security policy](SECURITY.md) for coverage and remaining checks.

## Warranty and liability

MicroKVM is provided “as is” for testing, without warranties to the extent permitted by applicable law. To the extent permitted by applicable law, the maintainer disclaims liability for damages arising from use of the software. Any rights and liabilities that applicable law makes mandatory still apply.

## Coffee support

I make small Windows tools for things that bug me at my desk. MicroKVM started because I wanted one key to switch between my PC and laptop. If it helps you too, you can support its development on Ko-fi.

[![ko-fi](https://ko-fi.com/img/githubbutton_sm.svg)](https://ko-fi.com/D8F42BFRV0)

## Source and build

MicroKVM source code is available under the [MIT License](LICENSE). The Windows ZIP includes the project license and the separate notices for its Go dependencies and the Kenney CC0 icons.

See [Contributing](CONTRIBUTING.md) for the pinned Go build and signing procedure. [Architecture](ARCHITECTURE.md) · [Privacy](PRIVACY.md)
