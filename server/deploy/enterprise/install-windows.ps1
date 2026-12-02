param(
    [Parameter(Mandatory = $true)][string]$Setup,
    [Parameter(Mandatory = $true)][ValidatePattern('^[A-Fa-f0-9]{40}$')][string]$Signer,
    [Parameter(Mandatory = $true)][ValidatePattern('^[A-Fa-f0-9]{64}$')][string]$Sha256,
    [Parameter(Mandatory = $true)][version]$Version
)
$ErrorActionPreference = 'Stop'

function Test-Publisher([string]$Path) {
    $signature = Get-AuthenticodeSignature -LiteralPath $Path
    return $signature.Status -eq 'Valid' -and $signature.SignerCertificate.Thumbprint -eq $Signer
}

function Installed-Version {
    $info = (Get-Item -LiteralPath $app).VersionInfo
    return [version]::new($info.FileMajorPart, $info.FileMinorPart, $info.FileBuildPart, $info.FilePrivatePart)
}

if ((Get-FileHash -Algorithm SHA256 -LiteralPath $Setup).Hash -ne $Sha256 -or !(Test-Publisher $Setup)) {
    throw 'QuietDesk setup identity or checksum did not match the assigned package.'
}
$programFiles = if ($env:ProgramW6432) { $env:ProgramW6432 } else { $env:ProgramFiles }
$app = Join-Path $programFiles 'QuietDesk Managed\QuietDesk-Managed.exe'

# Avoid invoking setup at every GPO startup once the assigned version is present.
if ((Test-Path -LiteralPath $app -PathType Leaf) -and (Test-Publisher $app) -and
    (Installed-Version) -ge $Version) {
    Write-Output 'QuietDesk managed package already installed.'
    exit 0
}
$result = Start-Process -FilePath $Setup -ArgumentList '/VERYSILENT', '/SUPPRESSMSGBOXES', '/NORESTART', '/SP-' -Wait -PassThru
if ($result.ExitCode -ne 0) {
    exit $result.ExitCode
}
if (!(Test-Path -LiteralPath $app -PathType Leaf) -or !(Test-Publisher $app) -or
    (Installed-Version) -ne $Version) {
    throw 'QuietDesk setup returned success but the assigned signed app was not detected.'
}
Write-Output 'QuietDesk managed package installed.'
