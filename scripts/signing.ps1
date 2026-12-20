# Load this script in the same PowerShell session used for the release build.
# Keep the signing key outside the source tree. No password is written in plain text.
$ErrorActionPreference="Stop"
if ($env:LANTERN_KEYSTORE -or $env:LANTERN_STORE_PASSWORD) {
    if (!$env:LANTERN_KEYSTORE -or !$env:LANTERN_STORE_PASSWORD -or !(Test-Path -LiteralPath $env:LANTERN_KEYSTORE -PathType Leaf)) {
        throw 'Set LANTERN_KEYSTORE and LANTERN_STORE_PASSWORD together, or leave both unset.'
    }
    return
}
if (!$env:LOCALAPPDATA -or !$env:JAVA_HOME) {throw 'Set JAVA_HOME before building on Windows.'}
$keytool=Join-Path $env:JAVA_HOME 'bin\keytool.exe'
if (!(Test-Path -LiteralPath $keytool)) {throw 'A JDK with keytool is required.'}
$keyDir=Join-Path $env:LOCALAPPDATA 'LanternShareBuild\keys'
$store=Join-Path $keyDir 'preview-v1.p12'
$sealed=Join-Path $keyDir 'preview-v1.dpapi'
if ((Test-Path -LiteralPath $store) -ne (Test-Path -LiteralPath $sealed)) {
    throw 'One signing file is missing. Restore the original pair to keep update compatibility.'
}
if (!(Test-Path -LiteralPath $store)) {
    New-Item -ItemType Directory -Path $keyDir -Force | Out-Null
    $bytes=New-Object byte[] 40
    $random=[Security.Cryptography.RandomNumberGenerator]::Create()
    try {$random.GetBytes($bytes)} finally {$random.Dispose()}
    $pass=[Convert]::ToBase64String($bytes)
    $protected=ConvertTo-SecureString $pass -AsPlainText -Force
    $protected | ConvertFrom-SecureString | Set-Content -LiteralPath $sealed -Encoding ascii
    $env:LANTERN_STORE_PASSWORD=$pass
    & $keytool -genkeypair -alias lantern -keyalg RSA -keysize 3072 -validity 10000 -storetype PKCS12 -keystore $store -storepass:env LANTERN_STORE_PASSWORD -dname "CN=Lantern Share Preview, OU=Local Build" -noprompt
    if ($LASTEXITCODE) { throw 'Could not generate the Android preview key.' }
} else {
    $secret=Get-Content -LiteralPath $sealed -Raw | ForEach-Object { ConvertTo-SecureString $_.Trim() }
    $env:LANTERN_STORE_PASSWORD=[Net.NetworkCredential]::new("",$secret).Password
}
$env:LANTERN_KEY_ALIAS="lantern"
$env:LANTERN_KEYSTORE=$store
