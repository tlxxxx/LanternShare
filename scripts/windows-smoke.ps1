#requires -Version 7.0
# Runs the real installer in an isolated /D= directory. No default profile,
# shell shortcuts or uninstall registration are used by this test.
param([Parameter(Mandatory)][string]$Output)
$ErrorActionPreference="Stop"
$OutputEncoding=[Text.UTF8Encoding]::new($false)
if (Get-Process -Name lantern_share -ErrorAction SilentlyContinue) {throw "Close other Lantern Share windows first."}
$root=Split-Path $PSScriptRoot -Parent
$work=Join-Path $root ('build\smoke\'+[Guid]::NewGuid().ToString('N'))
$install="$work\安装测试"
$extract="$work\extracted"
$profile="$work\profile"
$installer=Get-ChildItem -LiteralPath $Output -Filter '*-Windows-x64-Setup.exe'
$package=Get-ChildItem -LiteralPath $Output -Filter '*-Windows-x64.zip'
if (@($installer).Count -ne 1 -or @($package).Count -ne 1) {throw 'Expected one installer and one Windows zip'}
New-Item -ItemType Directory -Path $work |Out-Null
[IO.Compression.ZipFile]::ExtractToDirectory($package.FullName,$extract)
$base="$extract\LanternShare"
$files=Get-ChildItem -LiteralPath $base -Recurse -File
$marker="$install\保留我的文件.txt"
function Start-LanternInstallTest([int]$Expected=0) {
    $p=Start-Process -FilePath $installer.FullName -ArgumentList "/S /D=$install" -WindowStyle Hidden -PassThru -Wait
    if ($p.ExitCode -ne $Expected) {throw "Installer returned $($p.ExitCode), expected $Expected"}
    foreach ($source in $files) {
        $name=[IO.Path]::GetRelativePath($base,$source.FullName)
        if ((Get-FileHash -LiteralPath "$install\$name").Hash -ne (Get-FileHash -LiteralPath $source.FullName).Hash) {throw "Different content $name"}
    }
    Write-Output "Installer exit $Expected and $($files.Count) app files match"
}
Start-LanternInstallTest
[IO.File]::WriteAllText($marker,'preserve')
Start-LanternInstallTest
if (!(Test-Path -LiteralPath $marker)) {throw 'Upgrade removed an unrelated file'}
Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
public class LanternWindowTest {
    [DllImport("user32.dll", CharSet=CharSet.Unicode)]
    public static extern IntPtr FindWindow(string cls,string title);
    [DllImport("user32.dll")] public static extern uint GetWindowThreadProcessId(IntPtr hwnd,out uint owner);
    [DllImport("user32.dll")] public static extern bool IsWindowVisible(IntPtr hwnd);
    [DllImport("user32.dll")] public static extern bool PostMessage(IntPtr hwnd,uint msg,IntPtr arg,IntPtr data);
    [DllImport("user32.dll")] public static extern bool PostThreadMessage(uint id,uint msg,IntPtr arg,IntPtr data);
}
'@
function Start-LanternTestApp([string]$Folder,[bool]$Tray,[bool]$ThreadQuit=$false) {
    $p=Start-Process -FilePath "$Folder\lantern_share.exe" -WorkingDirectory $Folder -WindowStyle Hidden -PassThru
    try {
        $ownerId=[uint32]0
        for($try=0;$try -lt 100;$try++){
            if ($p.HasExited) {throw 'Launcher exited early'}
            $handle=[LanternWindowTest]::FindWindow('FLUTTER_RUNNER_WIN32_WINDOW','灯传 · Lantern Share')
            $threadId=[LanternWindowTest]::GetWindowThreadProcessId($handle,[ref]$ownerId)
            if ($ownerId -eq $p.Id -and (Test-Path -LiteralPath "$profile\lantern.db")){break}
            Start-Sleep -Milliseconds 150
        }
        if ($ownerId -ne $p.Id -or !$threadId -or !(Test-Path -LiteralPath "$profile\lantern.db")){throw 'No owned window or profile'}
        Start-Sleep -Milliseconds 1450
        $child=Get-CimInstance Win32_Process -Filter "ParentProcessId = $($p.Id)" |Where-Object Name -eq 'lantern-core.exe'
        if (!$child -or $child.ExecutablePath -ne "$Folder\lantern-core.exe") {throw 'Core unavailable'}
        if ($ThreadQuit) {
            [LanternWindowTest]::PostThreadMessage($threadId,0x12,0,0)|Out-Null
        } elseif($Tray) {
            Start-LanternInstallTest 2
            [LanternWindowTest]::PostMessage($handle,0x10,0,0)|Out-Null
            Start-Sleep -Milliseconds 600
            if ($p.HasExited -or [LanternWindowTest]::IsWindowVisible($handle)) {throw "Tray close failed"}
            [LanternWindowTest]::PostMessage($handle,0x8051,0,0x203)|Out-Null
            Start-Sleep -Milliseconds 600
            if (![LanternWindowTest]::IsWindowVisible($handle)) {throw "Tray restore failed"}
            Write-Output 'Tray close and restore passed'
            [LanternWindowTest]::PostMessage($handle,0x111,40002,0)|Out-Null
        } else {
            [LanternWindowTest]::PostMessage($handle,0x10,0,0)|Out-Null
        }
        if (!$p.WaitForExit(8000) -or $p.ExitCode -ne 0) {throw "Window did not exit normally, code $($p.ExitCode)"}
        $core=Get-Process -Id $child.ProcessId -ErrorAction SilentlyContinue
        if ($core -and !$core.WaitForExit(6000)) {throw 'Core remained after exit'}
        Write-Output "Window and its core closed, tray=$Tray threadQuit=$ThreadQuit"
    } finally {
        if (!$p.HasExited) { $p.Kill(); $p.WaitForExit(5000)|Out-Null }
        $p.Dispose()
    }
}
$previous=$env:LANTERN_PROFILE
try {
    $env:LANTERN_PROFILE=$profile
    Start-LanternTestApp $install $true
    Start-LanternTestApp $install $true $true
    $core="$install\lantern-core.exe"
    $state=('{"Op":"state"}'| & $core|ConvertFrom-Json).data
    if (!$state.ID -or !$state.Config.Tray){throw 'Unexpected first-run configuration'}
    $state.Config.Tray=$false
    $state.Config.Name='保留本机名称'
    $reply=@{Op='config';Config=$state.Config}|ConvertTo-Json -Depth 5 -Compress| & $core|ConvertFrom-Json
    if (!$reply.ok) {throw 'Cannot set test configuration'}
    Start-LanternTestApp $base $false
    $after=('{"Op":"state"}'| & $core|ConvertFrom-Json).data
    if ($state.ID -ne $after.ID -or $after.Config.Name -ne $state.Config.Name -or $after.Config.Tray) {throw 'Local identity or settings changed'}
    Write-Output 'Portable and installed launches retained the same profile and settings'
} finally { $env:LANTERN_PROFILE=$previous }
$u=Start-Process -FilePath "$install\Uninstall.exe" -ArgumentList '/S' -WindowStyle Hidden -PassThru -Wait
if ($u.ExitCode -ne 0) {throw "Uninstall exited with $($u.ExitCode)"}
for($try=0;$try -lt 60 -and (Test-Path -LiteralPath "$install\Uninstall.exe");$try++){Start-Sleep -Milliseconds 250}
$left=@(Get-ChildItem -LiteralPath $install -Force -Recurse)
if ($left.Count -ne 1 -or $left[0].FullName -ne $marker -or [IO.File]::ReadAllText($marker) -ne 'preserve' -or !(Test-Path -LiteralPath "$profile\lantern.db")) {throw 'Unexpected files after uninstallation'}
Write-Output 'Upgrade and uninstall preserved unrelated files and the separate local profile'
Write-Output "QA directory $work"
