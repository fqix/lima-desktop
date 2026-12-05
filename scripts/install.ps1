# Installs Lima Desktop on Windows from the GitHub releases of fqix/lima-desktop.
#
#   irm https://raw.githubusercontent.com/fqix/lima-desktop/main/scripts/install.ps1 | iex
#
# The script downloads the installer, checks it against the SHA256SUMS file of the release and
# runs it silently. The installer asks for administrator rights (a UAC prompt).
#
# Environment variables:
#   LIMA_DESKTOP_VERSION  release to install, e.g. v0.1.0 (default: the latest release)

# Everything runs inside a script block, so that nothing leaks into the session that the script
# was piped into, and a failure does not close that session.
& {
    $ErrorActionPreference = 'Stop'
    # Without this, Windows PowerShell 5.1 redraws a progress bar for every chunk and downloads
    # take many times longer.
    $ProgressPreference = 'SilentlyContinue'
    # Windows PowerShell 5.1 does not enable TLS 1.2 by default, and GitHub requires it.
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

    $repo = 'fqix/lima-desktop'

    # There is only an x64 installer. Windows on ARM runs it through emulation.
    $processor = $env:PROCESSOR_ARCHITECTURE
    if ($processor -ne 'AMD64' -and $processor -ne 'ARM64') {
        throw "Unsupported architecture: $processor"
    }
    $arch = 'amd64'

    $tag = $env:LIMA_DESKTOP_VERSION
    if ($tag) {
        if (-not $tag.StartsWith('v')) { $tag = "v$tag" }
    }
    else {
        # /releases/latest redirects to /releases/tag/<tag>. Reading the redirect needs no API
        # token and is not subject to the API rate limit.
        $request = [Net.WebRequest]::Create("https://github.com/$repo/releases/latest")
        $request.AllowAutoRedirect = $false
        $response = $request.GetResponse()
        $location = $response.Headers['Location']
        $response.Close()
        if ($location -notmatch '/releases/tag/(v[0-9][^/]*)$') {
            throw "Could not determine the latest release (got '$location'); set LIMA_DESKTOP_VERSION."
        }
        $tag = $Matches[1]
    }
    $version = $tag.Substring(1)
    $baseUrl = "https://github.com/$repo/releases/download/$tag"
    $package = "lima-desktop-$version-windows-$arch-installer.exe"

    $tmp = Join-Path ([IO.Path]::GetTempPath()) ("lima-desktop-install-" + [Guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $tmp | Out-Null
    try {
        Write-Host "Installing Lima Desktop $version (Windows, $arch)"
        $sums = Join-Path $tmp 'SHA256SUMS'
        $installer = Join-Path $tmp $package

        Write-Host 'Downloading SHA256SUMS'
        Invoke-WebRequest -UseBasicParsing -Uri "$baseUrl/SHA256SUMS" -OutFile $sums
        Write-Host "Downloading $package"
        Invoke-WebRequest -UseBasicParsing -Uri "$baseUrl/$package" -OutFile $installer

        $want = $null
        foreach ($line in Get-Content $sums) {
            $fields = $line -split '\s+'
            if ($fields.Count -ge 2 -and $fields[1] -eq $package) { $want = $fields[0] }
        }
        if (-not $want) { throw "SHA256SUMS of $tag does not list $package." }
        $got = (Get-FileHash -Algorithm SHA256 -Path $installer).Hash.ToLowerInvariant()
        if ($got -ne $want.ToLowerInvariant()) {
            throw "Checksum mismatch for ${package}: got $got, want $want."
        }
        Write-Host 'Checksum verified'

        # /S makes the NSIS installer run without its wizard.
        Write-Host 'Running the installer'
        $process = Start-Process -FilePath $installer -ArgumentList '/S' -Wait -PassThru
        if ($process.ExitCode -ne 0) {
            throw "The installer exited with code $($process.ExitCode)."
        }

        Write-Host ''
        Write-Host "Lima Desktop $version is installed. Start it from the Start menu."
    }
    finally {
        Remove-Item -Recurse -Force -Path $tmp -ErrorAction SilentlyContinue
    }
}
