# Network security audit

Date: 28 November 2026. Baseline: MicroKVM 0.2.0-beta.5. Follow-up: 0.2.0-beta.6.

An independent agent performed a defensive review of the Receiver listener, Windows interface restrictions, device pairing, certificate validation, Authenticator codes, session lifetime, input dispatch and local state. The review found no confirmed critical or high-severity remote authentication bypass. It was a source and local test review. Physical two-computer and approved VPN tests remain necessary for release assurance.

| Severity | Verified finding | Change and verification | Remaining risk |
| --- | --- | --- | --- |
| Medium | The Receiver applied its one-second admission delay after rejecting a socket from an unrelated address. | The listener now closes wrong-source sockets before entering the authentication path and checks the route ticker between accepts. The address filter has a fixture test. | Queueing and denial of service remain possible at the OS and LAN layers. Continuous-traffic route-change timing requires a Windows integration check. |
| Medium | An emergency stop could race session publication or a queued Receiver input operation. | Publication checks cancellation under the engine lock. Revocation and input dispatch share a session lock. Coordinated tests check a canceled publication and attempt dispatch after revocation. | Input already in an OS call can finish before the stop returns. Physical lock, unlock and real SendInput timing remain unverified. |
| Medium, conditional | Two interactive sessions for one Windows profile could use stale pairing or TOTP state. | An exclusive file handle covers that profile before settings load. A Windows test rejects a second handle and checks release. | Test coverage uses two handles in an isolated profile. Fast User Switching and Remote Desktop session behavior remain unverified. |
| Low | Both devices validate the approval exchange before local pin persistence. A later storage error can leave a one-sided pairing. | The error message now identifies the recovery on both computers. The existing tests exercise interrupted approval and durable state. | Independent saves are still possible. Reset pairing on both computers if one side cannot save. A storage fault on a physical pair remains unverified. |

## Verification

- Mutual TLS 1.3 checks cover the paired certificates, different certificates, missing client identity and invalid protocol versions. Session resumption stays disabled.
- OPAQUE tests cover a valid pattern, a wrong pattern, a different TLS channel binding and interrupted approval. Receiver approval is required locally.
- TOTP tests cover RFC vectors, replay and storage failure. Windows tests cover DPAPI, TPM-backed signing, expiration and emergency cancellation.
- Parser fuzzing ran 437,678 cases over ten seconds. The Go module checks, advisory scan and redacted Git secret scan passed during the review.
- No live network probes, exploitation or policy changes were performed. Test an approved LAN, interface or VPN route changes, Windows lock and sleep, and Receiver input cleanup before broader deployment.
