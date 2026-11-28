# Contributing

Use a standard Windows account and Go 1.26.11 for release verification. Run:

```powershell
go mod download
go mod verify
go vet ./...
go test -count=1 -v ./...
go test -run '^$' -fuzz '^FuzzReadPacket$' -fuzztime 20s -parallel 2
go run golang.org/x/vuln/cmd/govulncheck@v1.1.4 ./...
go run github.com/zricethezav/gitleaks/v8@v8.28.0 git --redact --no-banner
./scripts/build.ps1
```

The portable executable is built with CGO disabled, trimmed paths and mutable VCS stamping disabled. An unsigned executable should hash identically for the same source, module versions and compiler. ZIPs include file timestamps and signatures include signing metadata. Compare the unsigned executable hashes when reproducing the build.

The build writes a Windows x64 ZIP, CycloneDX SBOM and SHA-256 checksums under dist. Compare the ZIP checksum against the official release metadata when distribution is approved. Code signing requires an authorized Authenticode certificate in the current user’s certificate store, the Windows SDK SignTool path and an approved RFC 3161 timestamp service:

```powershell
./scripts/build.ps1 -SignTool $signToolPath -SigningThumbprint $certificateThumbprint -TimestampUrl $approvedTimestampUrl
```

The script verifies the signature before packaging and computes checksums after signing. Keep signing credentials and production Authenticator material out of CI. Publishing and paid signing require owner approval.

Use physical test devices for DDC/CI, lost connectivity, lock and sleep, monitor recovery, keyboard rollover, DPI, theme and accessibility. Record the environment and evidence. Report security issues privately via the route documented in [SECURITY.md](SECURITY.md).

## Publish a Windows beta

1. Build the Windows x64 ZIP from the commit you plan to tag. Check the ZIP and retest pairing, F12 in both directions, emergency disconnect and reconnecting after sleep on two PCs.
2. On GitHub, open **Releases → Draft a new release**. Create a version tag such as `v0.2.0-beta.9` pointing to that commit and select **Set as a pre-release**.
3. Attach the Windows x64 ZIP and the matching `MicroKVM-<version>-Windows-x64-SHA256SUMS.txt` file from `dist`. Include a short list of changes and state whether the executable is signed. GitHub adds source-code archives automatically.
4. Preview the draft and verify that the file names, checksums and version tag agree. Publish the release when it is ready for testing.

Keep the ZIP and its checksum together for each version. The ZIP includes the project’s MIT license and the notices for its dependencies. If you apply for SignPath Foundation signing, review its license, release and build requirements. [GitHub Releases](https://docs.github.com/en/repositories/releasing-projects-on-github/managing-releases-in-a-repository) · [SignPath requirements](https://signpath.org/terms)

## Update the Ko-fi link

Connect PayPal or Stripe in Ko-fi’s **Payment** settings to accept contributions. If the tip URL changes, update the link under **Coffee support** in the README and the `custom` entry in `.github/FUNDING.yml` for GitHub’s **Sponsor** button.

```yaml
custom: ["https://ko-fi.com/jakubskidk/tip"]
```

[Ko-fi payment setup](https://help.ko-fi.com/hc/en-us/articles/115003980093-How-do-I-get-paid) · [GitHub Sponsor button](https://docs.github.com/en/repositories/managing-your-repositorys-settings-and-features/customizing-your-repository/displaying-a-sponsor-button-in-your-repository)
