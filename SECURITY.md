# Security

The supported testing line is the current 0.2.0-beta series. The v0.1 prototype used a different protocol and authentication model. Read the [audit report](AUDIT_REPORT.md) before testing against real workloads.

After the project repository is published, use **Security → Advisories → Report a vulnerability** once the maintainer enables GitHub private vulnerability reporting. Private intake has been prepared in policy and must be enabled by the repository owner. [GitHub private reporting configuration](https://docs.github.com/en/code-security/how-tos/report-and-fix-vulnerabilities/configure-vulnerability-reporting/configure-for-a-repository)

Include the build version and SHA-256, affected feature, expected and observed behavior, and test conditions using synthetic values. Keep private keys, Authenticator enrollment QR codes, real input and internal network information out of reports and CI logs.

Keep the Receiver on a trusted LAN approved by the applicable network owner. If you suspect compromise, disconnect locally and revoke the device. Reset pairing on both devices to create fresh identities and enroll a new Authenticator secret. Rotate the Authenticator entry after a reset.
