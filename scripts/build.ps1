[CmdletBinding()]
param(
    [ValidatePattern('^[0-9]+\.[0-9]+\.[0-9]+(-[a-z0-9.-]+)?$')]
    [string] $Version = '0.2.0-beta.10',
    [string] $Go = 'go',
    [string] $Output = 'dist',
    [string] $SignTool,
    [ValidatePattern('^[A-Fa-f0-9]{40}$')]
    [string] $SigningThumbprint,
    [uri] $TimestampUrl
)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
Push-Location $root
try {
    if (-not [System.IO.Path]::IsPathRooted($Output)) { $Output = Join-Path $root $Output }
    New-Item -ItemType Directory -Force $Output | Out-Null
    $stage = Join-Path $Output "MicroKVM-$Version-Windows-x64"
    New-Item -ItemType Directory -Force $stage | Out-Null
    $exe = Join-Path $stage 'MicroKVM.exe'
    $archive = "$stage.zip"
    $env:GOOS = 'windows'
    $env:GOARCH = 'amd64'
    $env:CGO_ENABLED = '0'
    $env:GOTOOLCHAIN = 'local'
    $env:GOFLAGS = ''
    $toolchain = (& $Go env GOVERSION).Trim()
    if ($LASTEXITCODE -ne 0 -or $toolchain -ne 'go1.26.11') { throw 'Use the Go 1.26.11 toolchain for the release build.' }
    & $Go mod verify
    if ($LASTEXITCODE -ne 0) { throw 'Go module verification failed.' }
    & $Go build -mod=readonly -buildvcs=false -trimpath -ldflags '-H windowsgui -s -w -buildid=' -o $exe .
    if ($LASTEXITCODE -ne 0) { throw 'Windows x64 build failed.' }

    if ($SignTool -or $SigningThumbprint -or $TimestampUrl) {
        if (-not ($SignTool -and $SigningThumbprint -and $TimestampUrl)) { throw 'Signing requires SignTool, a certificate thumbprint, and an RFC 3161 timestamp URL.' }
        & $SignTool sign /sha1 $SigningThumbprint /fd SHA256 /tr $TimestampUrl.AbsoluteUri /td SHA256 $exe
        if ($LASTEXITCODE -ne 0) { throw 'Authenticode signing failed.' }
        & $SignTool verify /pa $exe
        if ($LASTEXITCODE -ne 0) { throw 'Authenticode signature verification failed.' }
    }

    $docs = @('LICENSE','README.md','SECURITY.md','THREAT_MODEL.md','PRIVACY.md','ARCHITECTURE.md','AUDIT_REPORT.md','NETWORK_AUDIT.md','CHANGELOG.md','CONTRIBUTING.md','SETUP.md')
    foreach ($doc in $docs) { Copy-Item -LiteralPath (Join-Path $root $doc) -Destination $stage }
    $goRoot = (& $Go env GOROOT).Trim()
    Copy-Item -Force -LiteralPath (Join-Path $goRoot 'LICENSE') -Destination (Join-Path $stage 'LICENSE-Go.txt')

    $goVersion = $toolchain.Substring(2)
    $goRef = "pkg:golang/stdlib@$goVersion"
    $appRef = "MicroKVM@$Version"
    $metadata = & $Go version -m -json $exe | ConvertFrom-Json
    if ($LASTEXITCODE -ne 0) { throw 'Could not read the executable dependency list.' }
    Copy-Item -Force -LiteralPath (Join-Path $root 'assets/kenney/LICENSE.txt') -Destination (Join-Path $stage 'LICENSE-Kenney-CC0.txt')
    $notices = @('LICENSE-Go.txt', 'LICENSE-Kenney-CC0.txt')
    $components = @(
        @{ type = 'library'; name = 'Go standard library'; version = $goVersion; purl = $goRef; 'bom-ref' = $goRef; licenses = @(@{ license = @{ id = 'BSD-3-Clause' } }) }
        @{ type = 'file'; name = 'Kenney Game Icons (embedded subset)'; 'bom-ref' = 'assets:kenney-game-icons'; licenses = @(@{ license = @{ id = 'CC0-1.0' } }); externalReferences = @(@{ type = 'website'; url = 'https://kenney.nl/assets/game-icons' }) }
    )
    foreach ($dep in $metadata.Deps) {
        $module = & $Go list -mod=readonly -m -json $dep.Path | ConvertFrom-Json
        if ($LASTEXITCODE -ne 0 -or $module.Version -ne $dep.Version -or $dep.Replace) { throw "Unexpected module metadata for $($dep.Path)." }
        $name = $dep.Path -replace '[^A-Za-z0-9.-]', '_'
        $licenses = @(Get-ChildItem -LiteralPath $module.Dir -File | Where-Object Name -Match '^(LICENSE|COPYING|NOTICE|PATENTS)(\..+)?$')
        if ($licenses.Count -eq 0) { throw "Missing license notice for $($dep.Path)." }
        foreach ($license in $licenses) {
            $destination = "$name-$($license.Name).txt"
            Copy-Item -Force -LiteralPath $license.FullName -Destination (Join-Path $stage $destination)
            $notices += $destination
        }
        $ref = "pkg:golang/$($dep.Path)@$($dep.Version)"
        $components += @{ type = 'library'; name = $dep.Path; version = $dep.Version; purl = $ref; 'bom-ref' = $ref }
    }
    $sbom = [ordered]@{
        bomFormat = 'CycloneDX'
        specVersion = '1.5'
        version = 1
        metadata = @{ component = @{ type = 'application'; name = 'MicroKVM'; version = $Version; 'bom-ref' = $appRef; licenses = @(@{ license = @{ id = 'MIT' } }) } }
        components = $components
        dependencies = @(
            @{ ref = $appRef; dependsOn = @($components | ForEach-Object { $_['bom-ref'] }) }
        )
    }
    $sbomPath = Join-Path $stage 'SBOM.cdx.json'
    ConvertTo-Json -InputObject $sbom -Depth 12 | Set-Content -LiteralPath $sbomPath -Encoding utf8
    # Use an allowlist so local test files and signing material never enter the ZIP.
    $files = @('MicroKVM.exe','SBOM.cdx.json') + $notices + $docs
    $paths = $files | ForEach-Object { Join-Path $stage $_ }
    Compress-Archive -LiteralPath $paths -DestinationPath $archive -Force
    $previews = @('01-role.png','02-network.png','03-receiver.png','03-controller.png','03-approve.png','04-authenticator.png','05-connect.png','06-ready.png','06-receiver-ready.png','widget.png','reconnect-controller.png','reconnect-receiver.png')
    $previewStage = Join-Path $stage 'docs/screenshots'
    New-Item -ItemType Directory -Force $previewStage | Out-Null
    $package = [System.IO.Compression.ZipFile]::Open($archive, [System.IO.Compression.ZipArchiveMode]::Update)
    try {
        foreach ($preview in $previews) {
            $relative = "docs/screenshots/$preview"
            $source = Join-Path $root $relative
            $destination = Join-Path $previewStage $preview
            Copy-Item -Force -LiteralPath $source -Destination $destination
            [System.IO.Compression.ZipFileExtensions]::CreateEntryFromFile($package, $destination, $relative) | Out-Null
        }
    } finally {
        $package.Dispose()
    }
    $checksums = Get-FileHash -LiteralPath $archive,$exe -Algorithm SHA256 | ForEach-Object {
        $name = if ($_.Path -eq $exe) { "$(Split-Path -Leaf $stage)/MicroKVM.exe" } else { Split-Path -Leaf $_.Path }
        '{0}  {1}' -f $_.Hash.ToLowerInvariant(), $name
    }
    $checksums | Set-Content -LiteralPath (Join-Path $Output 'SHA256SUMS.txt') -Encoding ascii
    $checksums | Set-Content -LiteralPath "$stage-SHA256SUMS.txt" -Encoding ascii
    Get-Item -LiteralPath $archive,$exe,$sbomPath
} finally {
    Pop-Location
}
