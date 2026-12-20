param([ValidateSet("all","windows","android","arm","arm64","amd64")][string] $Target="all")
$ErrorActionPreference="Stop"
$root=Split-Path $PSScriptRoot -Parent
$prev=@{}
foreach($k in @("GOOS","GOARCH","GOARM","CGO_ENABLED","CC")){$prev[$k]=[Environment]::GetEnvironmentVariable($k,"Process")}
Push-Location (Join-Path $root "engine")
try {
    if ($Target -in @("all","windows")) {
        $env:GOOS='windows';$env:GOARCH='amd64';$env:CGO_ENABLED='0'
        go build -trimpath -ldflags "-s -w" -o "$root\windows\runner\lantern-core.exe" ./cmd/desktop
        if($LASTEXITCODE){throw 'Windows core failed'}
    }
    if($Target -ne 'windows'){
        $env:GOOS='android';$env:CGO_ENABLED='1'
        foreach ($abi in @(@('arm64','arm64-v8a','aarch64-linux-android'),@('amd64','x86_64','x86_64-linux-android'),@('arm','armeabi-v7a','armv7a-linux-androideabi'))) {
            if($Target -notin @('all','android',$abi[0])){continue}
            $env:GOARCH=$abi[0]
            $dest=Join-Path $root "android\app\src\main\jniLibs\$($abi[1])"
            New-Item -ItemType Directory -Path $dest -Force | Out-Null
            if ($abi[0] -eq 'arm') {$env:GOARM="7"}
            $env:CC="$env:ANDROID_NDK_HOME\toolchains\llvm\prebuilt\windows-x86_64\bin\$($abi[2])26-clang.cmd"
            if (!(Test-Path -LiteralPath $env:CC)) {throw 'Set ANDROID_NDK_HOME to a Windows NDK with API 26 clang wrappers'}
            go build -trimpath -ldflags '-s -w -checklinkname=0 -extldflags=-Wl,-z,max-page-size=16384' -buildmode=c-shared -o "$dest\liblantern.so" ./cmd/mobile
            if($LASTEXITCODE){throw "Android $($abi[0]) failed"}
        }
    }
} finally {
    Pop-Location
    foreach($k in $prev.Keys){[Environment]::SetEnvironmentVariable($k,$prev[$k],"Process")}
}

