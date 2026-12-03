# Architecture

## Processes and trust

The application is a single native Win32 executable with Controller and Receiver roles. The Controller owns the keyboard and mouse hooks. It forwards physical input only after F12 arms a live authorized session and the DDC/CI change succeeds. The Receiver validates all frames and applies bounded input state through SendInput as an ordinary Windows user. Both machines provide a local emergency hotkey. The Receiver displays a visible active window and attempts DDC/CI restore when returning control.

## Pairing and sessions

The setup wizard creates an independent ECDSA P-256 certificate on each device. The Receiver displays six randomly selected blocks from a set of twelve. The Controller reads the pattern from the operator's clicks. A temporary pairing listener accepts the configured Controller address and permits one attempt per pattern within two minutes.

The Receiver prepares an ephemeral OPAQUE (RFC 9807) record locally. The OPAQUE exchange uses a separate TLS 1.3 ALPN and binds to that connection through the RFC 9266 TLS exporter. Once OPAQUE verifies the pattern, the Receiver asks for local approval. This starts a separate 90-second approval window and the devices confirm the approval over the same TLS channel before saving their peer pins. Each pin uses the first 128 bits of SHA-256 over the peer's DER certificate. The pattern and OPAQUE record are transient. Pairing cannot authorize input. The Receiver must finish TOTP enrollment before accepting an operational session. Existing v2 pairings keep their pins and legacy v0.1 shared-secret configurations require new pairing.

Go crypto/tls uses mutual TLS 1.3 and the microkvm-v2 ALPN identifier. Exact pins, certificate validity and certificate roles are checked during each handshake. Session tickets are disabled. After local scan confirmation, the Receiver uses DPAPI to save the QR secret and starts listening. A six-digit RFC 6238 code entered on the Controller completes enrollment on the first successful connection. The Receiver durably advances the last accepted 30-second step before enabling input. The current or immediately previous step can be accepted, provided it is newer than the persisted marker. Backoff applies to failures. The QR secret remains on the Receiver and on the Authenticator that scans it. The Microsoft Platform Crypto Provider creates a non-exportable key when compatible, with a DPAPI-protected software key used when the provider reports unsupported hardware or algorithm.

Quick reconnect is opt-in on the Receiver and uses a separate ALPN over the same pinned mutual TLS. The persisted TOTP step bounds the deadline. Reconnects do not renew it, and they never arm remote input. Windows sign-in autostart is per-user. Lock and sleep close the input session, and listening can restart once the interactive desktop is available.

## Network and input

The Receiver binds its selected IPv4 address and processes one socket at a time. Connections must match both configured addresses and the preferred direct route on the selected interface. Winsock limits outgoing IPv4 traffic to that interface. Both roles reject Windows configurations with weak-host IPv4 reception on an active interface. Route and interface validation recurs at two-second intervals and on each connection attempt. The firewall and VPN continue to enforce local policy.

The transport has a phase deadline for TLS and TOTP, an absolute 12-hour session cap, idle deadlines, a fixed 16-byte frame size, and a bounded write queue. Message fields, direction, order and input ranges are checked. Windows session and power events cancel I/O. The Controller restores local input immediately on emergency disconnect. DDC work stays on the connection worker and can fall back to the monitor buttons.
