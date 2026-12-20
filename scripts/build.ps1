#requires -Version 7.0
[CmdletBinding()]
param(
    [ValidateSet("all","windows","android")][string]$Target="all",
    [string]$Output,
    [switch]$Offline,
    [switch]$SkipTests,
    [switch]$NoPackage
)
$ErrorActionPreference="Stop"
$root=Split-Path $PSScriptRoot -Parent
if (!$IsWindows) {throw "Use PowerShell 7 on Windows."}
$env:FLUTTER_SUPPRESS_ANALYTICS="true"
$env:DART_SUPPRESS_ANALYTICS="true"
if (!$env:ANDROID_HOME -and $env:ANDROID_SDK_ROOT){$env:ANDROID_HOME=$env:ANDROID_SDK_ROOT}
if ($Target -ne 'windows') {
    if (!$env:ANDROID_HOME -or !$env:JAVA_HOME) {throw 'Set ANDROID_HOME and JAVA_HOME first.'}
    if (!$env:ANDROID_NDK_HOME){$env:ANDROID_NDK_HOME="$env:ANDROID_HOME\ndk\26.3.11579264"}
    $env:Path="$env:JAVA_HOME\bin;$env:Path"
}
function Assert-LanternBuild([string]$Name){
    if($LASTEXITCODE -ne 0){throw "$Name failed ($LASTEXITCODE)"}
}
Push-Location $root
try {
    if ($Offline) {flutter pub get --offline} else {flutter pub get}
    Assert-LanternBuild 'Dart dependencies'
    Push-Location "$root\engine"
    try {
        if (!$Offline){go mod download; Assert-LanternBuild 'Go dependencies'}
        go mod verify
        Assert-LanternBuild 'Go dependency verification'
        if (!$SkipTests) {
            go vet ./...
            Assert-LanternBuild 'go vet'
            go test -count=1 -timeout 180s .
            Assert-LanternBuild 'Go tests'
        }
    } finally {Pop-Location}
    & "$root\scripts\notices.ps1"
    if (!$SkipTests) {
        flutter analyze --no-pub
        Assert-LanternBuild 'Flutter static analysis'
        flutter test --no-pub -r expanded
        Assert-LanternBuild 'Flutter tests'
    }
    & "$root\scripts\core.ps1" $Target
    if ($Target -ne 'android') {
        flutter build windows --release --target lib/main.dart --no-pub
        Assert-LanternBuild 'Windows'
    }
    if ($Target -ne 'windows') {
        $previous=@{}
        foreach($k in @('LANTERN_STORE_PASSWORD','LANTERN_KEYSTORE','LANTERN_KEY_ALIAS','LANTERN_KEY_PASSWORD')) {
            $previous[$k]=[Environment]::GetEnvironmentVariable($k,'Process')
        }
        try {
            . "$root\scripts\signing.ps1"
            flutter build apk --release --target-platform android-arm,android-arm64,android-x64 --target lib/main.dart --no-pub
            Assert-LanternBuild 'Android'
        } finally {
            foreach($k in $previous.Keys){[Environment]::SetEnvironmentVariable($k,$previous[$k],'Process')}
        }
    }
    if (!$NoPackage) {
        & "$root\scripts\package.ps1" -Output $Output -Target $Target
    }
} finally {Pop-Location}
