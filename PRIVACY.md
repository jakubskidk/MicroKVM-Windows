# Privacy

MicroKVM sends keyboard and mouse events to the paired Receiver only while remote control is active. It sends monitor-switch control frames and heartbeats during the authenticated connection. A six-digit Authenticator code travels only over the pinned TLS connection during authorization. The Receiver keeps the enrollment secret local and displays it as a QR code for the Authenticator during setup.

The pairing pattern is displayed on the Receiver and entered by clicking on the Controller. MicroKVM sends encrypted protocol messages to verify the pattern, keeps the pattern in memory for the current attempt, and saves the confirmed certificate pin.

The app stores the role, selected network addresses, monitor choices, certificate and peer pin under the current Windows user in %LOCALAPPDATA%\MicroKVM\identity-v2.dat using DPAPI. The private signing key is stored by the Windows Platform Crypto Provider where supported, or inside the DPAPI data. The Receiver also stores its TOTP secret and the last accepted time step. Reset pairing removes saved settings and requests deletion of the saved TPM key.

MicroKVM has no telemetry, cloud services, user accounts, update checks, key recording, clipboard sharing, or screen, audio or file transfer. Remote input itself can still act in the Receiver’s signed-in applications. Operating-system protections, logs and policies apply.
