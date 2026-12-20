#requires -Version 7.0
# Collect native licenses in the same in-app page as Flutter's notices.
$ErrorActionPreference='Stop'
$root=Split-Path $PSScriptRoot -Parent
$records=[Collections.Generic.List[object]]::new()
function Add-LanternNotice([string] $Name, [string[]] $Paths) {
    if (!$Paths.Count) {throw "Missing license for $Name"}
    $text=foreach($path in $Paths) { [IO.File]::ReadAllText($path).Trim() }
    $records.Add([ordered]@{package=$Name; text=($text -join "`n`n").Replace("`r`n","`n")})
}
Push-Location (Join-Path $root 'engine')
try {
    $goBase=go env GOROOT
    Add-LanternNotice 'Go' (Join-Path $goBase 'LICENSE')
    $modules=go list -deps -f '{{with .Module}}{{.Path}}|{{.Version}}|{{.Dir}}{{end}}' ./cmd/desktop | Sort-Object -Unique
    if ($LASTEXITCODE) {throw "Unable to enumerate Go dependencies"}
    foreach($row in $modules) {
        $module,$version,$dir=$row.Split('|')
        if (!$module -or $module -eq 'lanternshare') {continue}
        $files=@(Get-ChildItem -LiteralPath $dir -File | Where-Object Name -match '^(COPYING|NOTICE|LICEN[CS]E|PATENTS)')
        if (Test-Path -LiteralPath "$dir\LICENSES") {
            $files+=Get-ChildItem -LiteralPath "$dir\LICENSES" -File
        }
        Add-LanternNotice "$module $version" ($files | Sort-Object FullName | Select-Object -ExpandProperty FullName)
    }
    Add-LanternNotice 'JourneyApps ZXing Android Embedded 4.3.0 / ZXing Core 3.4.1 / AndroidX' "$root\docs\Apache-2.0.txt"
    $json=ConvertTo-Json -InputObject $records.ToArray() -Depth 4 -Compress
    [IO.File]::WriteAllText("$root\assets\native_licenses.json",$json,[Text.UTF8Encoding]::new($false))
} finally {Pop-Location}
