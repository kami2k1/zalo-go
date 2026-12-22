[CmdletBinding()]
param([switch]$SkipTests)
$ErrorActionPreference = "Stop"
$oldOS, $oldArch, $oldCGO = $env:GOOS, $env:GOARCH, $env:CGO_ENABLED
Push-Location -LiteralPath $PSScriptRoot
function Invoke-GoBuildStep {
    & go @args
    if ($LASTEXITCODE -ne 0) { throw "Go failed: $args" }
}
function Get-LowerSha256([string]$Path) {
    return (Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash.ToLowerInvariant()
}
function Assert-CleanStagingDir([string]$Dir) {
    if (!(Test-Path -LiteralPath $Dir)) { return }
    $privatePatterns = @(
        '*.db', '*.db-wal', '*.db-shm', '*.sqlite*', '*.key',
        '*cookie*', '*session*', 'history-*', '.env*', '*.jsonl', '*.log', '*.pprof'
    )
    $hits = Get-ChildItem -LiteralPath $Dir -Recurse -Force | Where-Object {
        $name = $_.Name
        if ($name -eq 'build.json') { return $true }
        foreach ($pat in $privatePatterns) {
            if ($name -like $pat) { return $true }
        }
        return $false
    }
    if ($hits) {
        $list = ($hits | ForEach-Object { $_.FullName }) -join ', '
        throw "Refusing to package private or stray files in ${Dir}: $list"
    }
}
try {
    $canonicalWin = [System.IO.Path]::GetFullPath((Join-Path $PSScriptRoot 'dist/windows/ZaloGo.exe'))
    $legacyWin = [System.IO.Path]::GetFullPath((Join-Path $PSScriptRoot 'dist/ZaloGo.exe'))
    foreach ($proc in (Get-Process -Name 'ZaloGo' -ErrorAction SilentlyContinue)) {
        $procPath = ''
        try { $procPath = $proc.Path } catch {}
        if ($procPath) {
            $full = [System.IO.Path]::GetFullPath($procPath)
            if ($full -ieq $canonicalWin) {
                throw "ZaloGo is currently running from $full (PID $($proc.Id)). Close it before running build.ps1."
            }
            if ($full -ieq $legacyWin) {
                Write-Warning "Legacy process running from $full (PID $($proc.Id)). Switch to dist\ZaloGo.cmd or dist\windows\ZaloGo.exe after build."
            }
        }
    }

    $env:GOOS = "windows"
    $env:GOARCH = "amd64"
    $env:CGO_ENABLED = "0"
    New-Item -ItemType Directory -Force -Path dist/windows, dist/linux | Out-Null
    Assert-CleanStagingDir (Join-Path $PSScriptRoot 'dist/windows')
    Assert-CleanStagingDir (Join-Path $PSScriptRoot 'dist/linux')

    $dll = Join-Path $PSScriptRoot "dist/SDL2.dll"
    $expectedZipHash = "6CF9706EEFD0A4A06DC764007934D428AFAF029FABDD408A9E646048C91E18FB"
    $expectedDllHash = "B37740A72A7A9706216DF9F0134894BB7A850B356FD149398C67D874CBCFACB4"
    if (!(Test-Path -LiteralPath $dll)) {
        $zip = Join-Path $PSScriptRoot "dist/SDL2-2.32.10-win32-x64.zip"
        Invoke-WebRequest -Uri "https://github.com/libsdl-org/SDL/releases/download/release-2.32.10/SDL2-2.32.10-win32-x64.zip" -OutFile $zip
        if ((Get-FileHash -LiteralPath $zip -Algorithm SHA256).Hash -ne $expectedZipHash) { throw "Unexpected SDL archive" }
        Expand-Archive -LiteralPath $zip -DestinationPath dist/sdl-2.32.10 -Force
        Copy-Item -LiteralPath dist/sdl-2.32.10/SDL2.dll -Destination $dll
    }
    if ((Get-FileHash -LiteralPath $dll -Algorithm SHA256).Hash -ne $expectedDllHash) { throw "Unexpected SDL runtime" }
    Copy-Item -LiteralPath $dll -Destination dist/windows/SDL2.dll -Force

    $nowUtc = (Get-Date).ToUniversalTime()
    $releaseBuild = 'native-' + $nowUtc.ToString('yyyyMMddTHHmmssZ')
    $releaseCommit = ''
    try {
        $rev = (& git rev-parse HEAD 2>$null | Select-Object -First 1)
        if ($LASTEXITCODE -eq 0 -and $rev) {
            $releaseCommit = $rev.Trim()
            $dirty = & git status --porcelain -- . 2>$null
            if ($LASTEXITCODE -eq 0 -and $dirty) {
                $releaseCommit += '-dirty'
            }
        }
    } catch {}
    $releaseFlags = "-s -w -X main.buildID=$releaseBuild"
    if ($releaseCommit) {
        $releaseFlags += " -X main.buildCommit=$releaseCommit"
    }

    Invoke-GoBuildStep run ./tools/icons
    if (!$SkipTests) {
        Invoke-GoBuildStep test -count=1 ./internal/...
        Invoke-GoBuildStep vet ./...
        Invoke-GoBuildStep test -c -o dist/ui-check.exe .
        $oldAudio = $env:SDL_AUDIODRIVER
        try {
            $env:SDL_AUDIODRIVER = "dummy"
            & .\dist\ui-check.exe '-test.count=1' '-test.timeout=360s'
            if ($LASTEXITCODE -ne 0) { throw "Desktop tests failed" }
        } finally { $env:SDL_AUDIODRIVER = $oldAudio }
    }
    Invoke-GoBuildStep build -trimpath -ldflags "$releaseFlags -H windowsgui" -o dist/windows/ZaloGo.exe .
    Invoke-GoBuildStep build -trimpath -ldflags $releaseFlags -o dist/measure.exe .
    $verRaw = & .\dist\measure.exe --version
    if ($LASTEXITCODE -ne 0) { throw "measure.exe --version failed" }
    $verObj = $verRaw | ConvertFrom-Json
    if ($verObj.build -ne $releaseBuild) { throw "Embedded build ID mismatch: got $($verObj.build), expected $releaseBuild" }

    $env:GOOS = "linux"
    $env:GOARCH = "amd64"
    if (!$SkipTests) {
        Invoke-GoBuildStep vet ./...
    }
    Invoke-GoBuildStep build -trimpath -ldflags $releaseFlags -o dist/zalo-go-linux-amd64 .
    Copy-Item -LiteralPath dist/zalo-go-linux-amd64 -Destination dist/linux/zalo-go -Force

    foreach ($folder in "dist/windows","dist/linux") {
        Copy-Item -LiteralPath README.md,FEATURES.md,README-SDL.txt,LICENSE -Destination $folder -Force
        Copy-Item -LiteralPath assets/fonts/OFL-BeVietnamPro.txt,assets/fonts/Apache-MaterialIcons.txt,assets/fonts/FONT-NOTICES.md -Destination $folder -Force
    }
    Copy-Item -LiteralPath tools/Du-lieu-mau.cmd -Destination dist/windows -Force
    Copy-Item -LiteralPath tools/ZaloGo.cmd -Destination dist/windows -Force
    Copy-Item -LiteralPath tools/Du-lieu-mau.cmd -Destination dist -Force
    Copy-Item -LiteralPath tools/ZaloGo.cmd -Destination dist -Force

    $goVersion = (& go version).Trim()
    $buildMeta = [ordered]@{
        build                   = $releaseBuild
        commit                  = $releaseCommit
        built_at_utc            = $nowUtc.ToString('yyyy-MM-ddTHH:mm:ssZ')
        go                      = $goVersion
        windows                 = 'windows/ZaloGo.exe'
        windows_sha256          = (Get-LowerSha256 (Join-Path $PSScriptRoot 'dist/windows/ZaloGo.exe'))
        windows_launcher        = 'ZaloGo.cmd'
        windows_sample_launcher = 'Du-lieu-mau.cmd'
        measure                 = 'measure.exe'
        measure_sha256          = (Get-LowerSha256 (Join-Path $PSScriptRoot 'dist/measure.exe'))
        linux                   = 'linux/zalo-go'
        linux_sha256            = (Get-LowerSha256 (Join-Path $PSScriptRoot 'dist/linux/zalo-go'))
        sdl2_dll_sha256         = (Get-LowerSha256 (Join-Path $PSScriptRoot 'dist/windows/SDL2.dll'))
        packages                = [ordered]@{
            windows   = 'zalo-go-windows-amd64.zip'
            linux     = 'zalo-go-linux-amd64.tar.gz'
            checksums = 'SHA256SUMS.txt'
        }
    }
    $buildJson = ($buildMeta | ConvertTo-Json -Depth 4) + "`n"
    [System.IO.File]::WriteAllText((Join-Path $PSScriptRoot 'dist/build.json'), $buildJson, (New-Object System.Text.UTF8Encoding($false)))

    & python -X utf8 tools/package_release.py
    if ($LASTEXITCODE -ne 0) { throw "Release verification failed" }
    if (Test-Path -LiteralPath $legacyWin) {
        Write-Warning "Legacy dist\ZaloGo.exe is still present; always launch dist\ZaloGo.cmd or dist\windows\ZaloGo.exe."
    }
} finally {
    $env:GOOS, $env:GOARCH, $env:CGO_ENABLED = $oldOS, $oldArch, $oldCGO
    Pop-Location
}
