# MicroKVM threat model

## Boundaries

The Controller owns physical keyboard and mouse capture. The Receiver may inject input only after an authenticated session and an explicit F12 switch. Each computer runs under an ordinary interactive Windows account. The selected IPv4 address, interface and direct route restrict transport. Separate pinned identities and TOTP establish trust. Windows remains responsible for user privilege, protected desktops and endpoint policy.

| Threat | Design control | Remaining exposure |
| --- | --- | --- |
| Malicious LAN device or interception | Exact peer IPv4, independent certificates, OPAQUE bound to the pairing TLS channel, Receiver approval and pinned mutual TLS 1.3 for sessions. | Each displayed pattern allows one online attempt. LAN peers can still disrupt pairing. |
| Stolen pairing credentials | Pairing pattern expires in two minutes, stays out of network messages, and requires a separate local approval. Private signing keys use Windows user protection and TPM storage when available. Receiver stores TOTP with DPAPI. | An observer who sees the pattern can attempt to pair during its lifetime. Approve only after making the clicks in person. Same-user malware can read process memory or request signatures. |
| Compromised paired device | TOTP gates new connections by default. Opt-in quick reconnect trusts only the pinned peer for the remainder of a 12-hour window after the last accepted TOTP. Remote state is visible and locally terminable. | A compromised authorized Controller can act with the Receiver user's privileges. |
| Authentication bypass or replay | TLS proof of possession, strict ALPN, fresh handshakes, durable TOTP time-step high-water mark, session expiry. | Local state rollback and live phishing fall outside the trust boundary. |
| Malformed frames, input injection or exhaustion | Fixed frame size, directional and state validation, bounded key state and queues, rate limits and deadlines. | A peer may consume its allowance or interrupt a session. |
| Privilege escalation | Standard user process, Windows UIPI, interactive desktop checks, lock and power notifications. | Remote input can invoke actions normally available to the Receiver user. |
| VPN, interface or route changes | Restrict the socket and terminate on loss of the selected on-link route. | The application cannot determine whether an organization authorizes use. |
| Supply chain or malicious update | Versioned build tooling, checksums, SBOM and signing preparation. Users install releases manually. | Checksums alone do not establish publisher identity. |

Emergency recovery releases local suppression before network or display work. The monitor may need manual input selection if neither computer can reach DDC/CI. Physical and Windows session testing is required before production use.
