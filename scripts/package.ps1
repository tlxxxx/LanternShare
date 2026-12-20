#requires -Version 7.0
[CmdletBinding()]
param(
    [string]$Output,
    [ValidateSet("all","windows","android","source")][string]$Target="all",
    [string]$NSIS=$env:LANTERN_NSIS,
    [string]$CrtDir=$env:LANTERN_CRT,
    [string]$APK,
    [string]$BuildTools
)
$ErrorActionPreference="Stop"
$root=Split-Path $PSScriptRoot -Parent
$cfg=Get-Content "$root\pubspec.yaml" -Raw -Encoding UTF8
if ($cfg -notmatch '(?m)^version:\s*(\d+\.\d+\.\d+)\+(\d+)\s*$') {throw "Invalid pubspec version"}
$version=$Matches[1]
$prefix="LanternShare-$version"
if (!$Output) {$Output="$root\dist\$version"}
$dest=[IO.Path]::GetFullPath($Output)
New-Item -ItemType Directory -Path $dest -Force|Out-Null
$utf8=[Text.UTF8Encoding]::new($false)

function New-LanternZip([string]$Base,[string]$Zipfile,[object[]]$Sources,[string]$Subdir='') {
    $temp=$Zipfile+'.'+[Guid]::NewGuid().ToString('N')+'.tmp'
    $zip=[IO.Compression.ZipFile]::Open($temp,[IO.Compression.ZipArchiveMode]::Create)
    try {
        foreach ($source in ($Sources | Sort-Object FullName)) {
            $local=[IO.Path]::GetRelativePath($Base,$source.FullName).Replace('\','/')
            if ($local.StartsWith('../') -or ($source.Attributes -band [IO.FileAttributes]::ReparsePoint)) {throw "Unexpected source $local"}
            [IO.Compression.ZipFileExtensions]::CreateEntryFromFile($zip,$source.FullName,"$Subdir$local",[IO.Compression.CompressionLevel]::Optimal)|Out-Null
        }
    } finally { $zip.Dispose() }
    [IO.File]::Move($temp,$Zipfile,$true)
}

if ($Target -in @('all','windows')) {
    if (!$NSIS) {
        $cmd=Get-Command makensis.exe -ErrorAction SilentlyContinue
        if ($cmd) {$NSIS=$cmd.Source}
        elseif (Test-Path "$env:LOCALAPPDATA\electron-builder\Cache") {
            $NSIS=Get-ChildItem "$env:LOCALAPPDATA\electron-builder\Cache" -Filter makensis.exe -File -Recurse |
                Where-Object {Test-Path "$($_.DirectoryName)\Include\MUI2.nsh"} |
                Sort-Object LastWriteTime -Descending | Select-Object -First 1 -ExpandProperty FullName
        }
    }
    if (!$NSIS -or !(Test-Path -LiteralPath $NSIS)) {throw "Set LANTERN_NSIS to makensis.exe from NSIS 3"}
    if (!$CrtDir) {
        $tool=Join-Path ([Environment]::GetFolderPath("ProgramFilesX86")) 'Microsoft Visual Studio\Installer\vswhere.exe'
        $vs=& $tool -latest -products '*' -requires Microsoft.VisualStudio.Component.VC.Tools.x86.x64 -property installationPath
        if (!$vs) {throw 'Visual Studio C++ Build Tools not found'}
        $CrtDir=(Get-ChildItem "$vs\VC\Redist\MSVC\*\x64\Microsoft.VC*.CRT" -Directory|Sort-Object FullName -Descending|Select-Object -First 1).FullName
    }
    if (!$CrtDir) {throw "Set LANTERN_CRT to the x64 Microsoft.VC*.CRT directory"}
    $work=Join-Path $root ('build\pack\'+[Guid]::NewGuid().ToString('N'))
    $stage="$work\app"
    New-Item -ItemType Directory -Path $stage -Force|Out-Null
    $app="$root\build\windows\x64\runner\Release"
    foreach ($part in @("lantern_share.exe","lantern-core.exe","flutter_windows.dll","data")){
        Copy-Item -LiteralPath "$app\$part" -Destination $stage -Recurse
    }
    foreach ($part in @("msvcp140.dll","vcruntime140.dll","vcruntime140_1.dll")){
        Copy-Item -LiteralPath "$CrtDir\$part" -Destination $stage
    }
    if ((Get-FileHash "$stage\lantern-core.exe").Hash -ne (Get-FileHash "$root\windows\runner\lantern-core.exe").Hash){throw "Rebuild Windows after changing the core"}
    foreach($file in @("data\app.so","data\icudtl.dat","data\flutter_assets\NOTICES.Z","data\flutter_assets\assets\native_licenses.json")){
        if (!(Test-Path -LiteralPath "$stage\$file")) {throw "Missing Flutter asset $file"}
    }
    $files=@(Get-ChildItem -LiteralPath $stage -Recurse -File)
    $directories=Get-ChildItem -LiteralPath $stage -Recurse -Directory | Sort-Object {$_.FullName.Length} -Descending
    $lines=foreach ($item in @($files)+@($directories)) {
        $relative=[IO.Path]::GetRelativePath($stage,$item.FullName)
        if($relative -notmatch '^[a-zA-Z0-9_.\\ -]+$' -or $relative.Contains('..')){throw "Unexpected installer member $relative"}
        $action=if($item.PSIsContainer){'RMDir'}else{'Delete'}
        $action+' "$INSTDIR\'+$relative+'"'
    }
    $manifest="$work\remove.nsh"
    [IO.File]::WriteAllLines($manifest,[string[]]$lines,[Text.UTF8Encoding]::new($true))
    $kb=[int][Math]::Ceiling(($files|Measure-Object -Property Length -Sum).Sum/1024)
    $name="$prefix-Windows-x64-Setup.exe"
    & $NSIS /V2 /INPUTCHARSET UTF8 "/DVERSION=$version" "/DICONFILE=$root\windows\runner\resources\app_icon.ico" "/DDESTFILE=$work\$name" "/DSTAGE=$stage" "/DDELETE_MANIFEST=$manifest" "/DSIZEKB=$kb" "$PSScriptRoot\installer.nsi"
    if($LASTEXITCODE -or !(Test-Path -LiteralPath "$work\$name")){throw 'Windows installer failed'}
    Copy-Item -LiteralPath "$work\$name" -Destination "$dest\$name" -Force
    New-LanternZip $stage "$dest\$prefix-Windows-x64.zip" $files "LanternShare/"
    Write-Output "Windows stage $stage"
}

if ($Target -in @('all','android')) {
    if (!$APK) {$APK="$root\build\app\outputs\flutter-apk\app-release.apk"}
    if (!$BuildTools) {$BuildTools="$env:ANDROID_HOME\build-tools\36.0.0"}
    & "$BuildTools\apksigner.bat" verify --verbose --print-certs $APK
    if ($LASTEXITCODE) {throw "Invalid Android signature"}
    & "$BuildTools\zipalign.exe" -c -P 16 4 $APK
    if ($LASTEXITCODE) {throw "APK does not have 16 KiB zip alignment"}
    $zip=[IO.Compression.ZipFile]::OpenRead($APK)
    try {
        foreach ($abi in 'arm64-v8a','armeabi-v7a','x86_64') {
            foreach ($name in 'app','flutter','lantern') {
                if (!$zip.GetEntry("lib/$abi/lib$name.so")) {throw "Missing $abi lib$name.so"}
            }
        }
    } finally {$zip.Dispose()}
    Copy-Item -LiteralPath $APK -Destination "$dest\$prefix-Android.apk" -Force
}

if ($Target -in @('all','source')) {
    # Explicit source roots keep caches, machine-local config and signing keys out of the archive.
    $list=foreach ($part in @('lib','engine','test','windows','assets','tool','scripts','docs','supabase','android')) {
        Get-ChildItem -LiteralPath "$root\$part" -File -Force -Recurse |
          Where-Object {
              $local=[IO.Path]::GetRelativePath($root,$_.FullName).Replace('\','/')
              $local -notmatch '^docs/(HANDOFF-|ANDROID-QA-CODEX)' -and
              $local -notmatch '(^|/)(build|ephemeral|jniLibs|node_modules|\.dart_tool|\.gradle|\.kotlin|\.cxx|\.idea|\.vscode|\.git|dist|release|\.cache|\.externalNativeBuild)/' -and
              $_.Name -notmatch '^(\.env.*|local\.properties|key\.properties|GeneratedPluginRegistrant\.java|lantern-core\.exe)$' -and
              $_.Name -notmatch '\.(apk|aab|exe|dll|lib|iml|pem|pfx|dpapi|key|jks|keystore|p12|db|sqlite|part|log|so|dmp|user|bak|tmp|class|aar|pdb)$' -and
              ($_.Extension -ne '.jar' -or $local -eq 'android/gradle/wrapper/gradle-wrapper.jar')
          }
    }
    foreach ($part in @('.gitignore','.metadata','pubspec.yaml','pubspec.lock','analysis_options.yaml','README.md')){
        $list+=Get-Item -LiteralPath "$root\$part" -Force
    }
    New-LanternZip $root "$dest\$prefix-Source.zip" $list "LanternShare/"
    foreach ($f in @('使用指南.md','测试报告.md')) {
        Copy-Item -LiteralPath "$root\docs\$f" -Destination $dest -Force
    }
    Copy-Item -LiteralPath "$root\supabase\setup.sql" -Destination "$dest\Supabase-Setup.sql" -Force
}
$expected=@("$prefix-Windows-x64-Setup.exe","$prefix-Windows-x64.zip","$prefix-Android.apk","$prefix-Source.zip","使用指南.md","测试报告.md","Supabase-Setup.sql")
$sums=foreach($item in $expected) {
    if (Test-Path -LiteralPath "$dest\$item") {
        (Get-FileHash -LiteralPath "$dest\$item" -Algorithm SHA256).Hash.ToLowerInvariant()+'  '+$item
    } elseif ($Target -eq 'all') {throw "Missing output $item"}
}
[IO.File]::WriteAllLines("$dest\SHA256SUMS.txt",[string[]]$sums,$utf8)
Write-Output "Output $dest"
