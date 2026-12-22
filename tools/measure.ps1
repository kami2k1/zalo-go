# Offline only. Run build.ps1 before this script (or pass -ExePath) to measure the current sources.
[CmdletBinding()]
param(
    [switch]$RepeatOnly,
    [string]$LogPath,
    [string]$ExePath,
    [string]$Idle
)
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$defaultExe = Join-Path $root 'dist\measure.exe'
$exe = if ($ExePath) { $ExePath } else { $defaultExe }
if (!(Test-Path -LiteralPath $exe)) { throw "Missing benchmark binary: $exe (run build.ps1 first or pass -ExePath)." }
$exe = (Resolve-Path -LiteralPath $exe).Path
$dll = Join-Path (Split-Path -Parent $exe) 'SDL2.dll'
if (!(Test-Path -LiteralPath $dll)) { throw "Missing SDL2.dll next to $exe." }
if (!$LogPath) {
    $LogPath = Join-Path $root 'dist\load-windows.txt'
}

$exeSha = (Get-FileHash -LiteralPath $exe -Algorithm SHA256).Hash.ToLowerInvariant()
$buildJsonPath = Join-Path $root 'dist\build.json'
if ($exe -ieq [System.IO.Path]::GetFullPath($defaultExe) -and (Test-Path -LiteralPath $buildJsonPath)) {
    try {
        $meta = Get-Content -LiteralPath $buildJsonPath -Raw -Encoding utf8 | ConvertFrom-Json
        if ($meta.measure_sha256 -and $meta.measure_sha256.ToLowerInvariant() -ne $exeSha) {
            Write-Warning "dist\measure.exe SHA-256 ($exeSha) differs from dist\build.json ($($meta.measure_sha256))."
        }
    } catch {}
}

$verLine = (& $exe --version | Select-Object -First 1)
if ($LASTEXITCODE -ne 0) { throw "Failed to query --version from $exe" }

$cases = @(
    'load --compact --groups 2000 --messages 20000 --rate 2000 --archive'
    'load --compact --groups 2000 --messages 100000 --hot --rate 10000 --archive'
)
if (!$RepeatOnly) {
    $cases = @(
        'load --groups 2000 --messages 100000'
        'load --groups 2000 --messages 1000000'
        'load --groups 2000 --messages 100000 --gpu'
        'load --compact --groups 2000 --messages 20000 --rate 2000'
    ) + $cases + @('load --compact --groups 2000 --messages 100000 --archive')
}
$log = @(
    'Windows amd64 / Memory in bytes. Phase,private WS,total WS,private commit,peak WS,peak pagefile',
    "binary=$exe sha256=$exeSha",
    "version=$verLine"
)
foreach ($case in $cases) {
    $arguments = $case.Split(' ')
    if ($Idle) {
        $arguments += @('--idle', $Idle)
    }
    $count = $arguments[[array]::IndexOf($arguments, '--messages') + 1]
    $caseCmd = $arguments -join ' '
    Write-Output $caseCmd
    $lines = & $exe @arguments
    if ($LASTEXITCODE -ne 0 -or
        !($lines -match '^driver=') -or
        !($lines -match '^build=') -or
        !($lines -match '^initial,') -or
        !($lines -match "^groups=2000 dispatched=$count accepted=$count duplicates=0 rejected=0 ") -or
        !($lines -match '^wall=.*flush_wait=.*cpu_one_core=') -or
        !($lines -match '^complete,')) {
        throw "Missing events or incomplete measurement in $caseCmd"
    }
    if ($arguments -contains '--archive') {
        if (!($lines -match '^before_flush,') -or !($lines -contains "archive_rows=$count") -or !($lines -contains 'archive=flushed')) {
            throw "History flush/count mismatch in $caseCmd"
        }
    } elseif (!($lines -match '^burst,')) {
        throw "Missing burst memory sample in $caseCmd"
    }
    $lines
    $log += $caseCmd
    $log += $lines
}
$logText = ($log -join "`n") + "`n"
$parent = Split-Path -Parent $LogPath
if ($parent) { New-Item -ItemType Directory -Force -Path $parent | Out-Null }
[System.IO.File]::WriteAllText($LogPath, $logText, (New-Object System.Text.UTF8Encoding($false)))
