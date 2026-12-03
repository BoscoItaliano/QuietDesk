param(
    [Parameter(Mandatory = $true)][guid]$Rollout,
    [Parameter(Mandatory = $true)][ValidatePattern('^[A-Fa-f0-9]{40}$')][string]$TrustedSigner,
    [switch]$Install
)
#Requires -RunAsAdministrator
$ErrorActionPreference = 'Stop'

$programFiles = if ($env:ProgramW6432) { $env:ProgramW6432 } else { $env:ProgramFiles }
$root = Join-Path $programFiles 'QuietDesk Managed'
$worker = Join-Path $root 'QuietDeskMachine.exe'
$app = Join-Path $root 'QuietDesk-Managed.exe'
$control = Join-Path $root 'MachineState\Control'
$id = $Rollout.ToString()
$setup = Join-Path $control "rollout-$id.exe"
$journal = Join-Path $control "rollout-$id.result"
$operatorLock = Join-Path $control 'rollout-operator.lock'

function Request-Update([string]$Action, $Package = $null) {
    $arguments = @('update', $id, $Action)
    if ($null -ne $Package) {
        $arguments += @($Package.version, $Package.sha256, $Package.signer)
    }
    $output = & $worker @arguments
    if ($LASTEXITCODE -ne 0) { throw "Managed service did not acknowledge $Action." }
    return ($output | ConvertFrom-Json)
}

function Assert-Publisher([string]$Path) {
    $signature = Get-AuthenticodeSignature -LiteralPath $Path
    if ($signature.Status -ne 'Valid' -or $signature.SignatureType -ne 'Authenticode' -or
        !$signature.TimeStamperCertificate -or $signature.SignerCertificate.Thumbprint -ne $TrustedSigner) {
        throw "The Authenticode publisher or trust check failed for $Path."
    }
}

function File-Version($VersionInfo) {
    return [version]::new($VersionInfo.FileMajorPart, $VersionInfo.FileMinorPart,
        $VersionInfo.FileBuildPart, $VersionInfo.FilePrivatePart)
}

function Save-Result([string]$State) {
    $tmp = "$journal.tmp"
    $bytes = [System.Text.Encoding]::ASCII.GetBytes($State)
    $file = [System.IO.File]::Open($tmp, 'Create', 'Write', 'None')
    try {
        $file.Write($bytes, 0, $bytes.Length)
        $file.Flush($true)
    } finally {
        $file.Dispose()
    }
    if ([System.IO.File]::Exists($journal)) {
        [System.IO.File]::Replace($tmp, $journal, $null)
    } else {
        [System.IO.File]::Move($tmp, $journal)
    }
}

$lock = [System.IO.File]::Open($operatorLock, 'OpenOrCreate', 'Write', 'None')
try {
    Assert-Publisher $worker
    $reply = Request-Update 'inspect'
    $package = $reply.package
    if ($package.signer -ne $TrustedSigner) {
        if ($reply.state -in @('queued', 'ready')) {
            Request-Update 'preflight-failed' $package | Out-Null
        }
        throw 'The approved publisher differs from the local trusted publisher.'
    }
    if (Test-Path -LiteralPath $journal) {
        $state = Get-Content -Raw -LiteralPath $journal
        if ($state -notin @('succeeded', 'failed')) {
            throw 'Installation outcome is uncertain. Inspect Setup logs and the signed installed version before reporting a result.'
        }
        Request-Update $state $package | Out-Null
        Write-Output "Managed installation result reported: $state."
        return
    }
    if ($reply.state -eq 'succeeded') {
        Write-Output 'This device already reported the approved installation.'
        return
    }
    if ($reply.state -in @('running', 'failed')) {
        throw 'Check the update state and Setup logs before scheduling any further installation.'
    }

    $lease = $null
    try {
        $item = Get-Item -LiteralPath $setup
        if (!$item.Exists -or ($item.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
            throw 'Stage the approved Setup as a regular file in the protected Control directory.'
        }
        $lease = [System.IO.File]::Open($setup, 'Open', 'Read', 'Read')
        $arch = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
        $target = switch ($arch) { 'AMD64' { 'x64' }; 'ARM64' { 'arm64' }; default { throw 'Unsupported Windows architecture.' } }
        Assert-Publisher $setup
        if ((Get-FileHash -Algorithm SHA256 -InputStream $lease).Hash -ne $package.sha256 -or
            $item.VersionInfo.FileDescription -ne "QuietDesk Managed Setup ($target)" -or
            (File-Version $item.VersionInfo) -ne [version]$package.version) {
            throw 'Setup checksum, managed product, architecture or signed version did not match the approved package.'
        }
        Assert-Publisher $app
        $installed = File-Version (Get-Item -LiteralPath $app).VersionInfo
        if ($installed -gt [version]$package.version) { throw 'The approved version would downgrade this installation.' }
    } catch {
        if ($null -ne $lease) { $lease.Dispose() }
        Request-Update 'preflight-failed' $package | Out-Null
        throw
    }

    try {
        Request-Update 'ready' $package | Out-Null
        if (!$Install) {
            Write-Output 'Preflight passed. Use -Install in the approved wave and maintenance window to open Setup.'
            return
        }
        $action = if ($installed -eq [version]$package.version) { 'confirm' } else { 'claim' }
        $claimClock = [System.Diagnostics.Stopwatch]::StartNew()
        $permit = Request-Update $action $package
        if (!$permit.permit) {
            if ($permit.state -eq 'succeeded') {
                Write-Output 'The exact approved signed version is already installed.'
                return
            }
            throw "Installation is not released. Check the wave, maintenance window, device heartbeat and pending result in Managed Updates. Device state: $($permit.state)."
        }
        Save-Result 'uncertain'
        try {
            if ($claimClock.Elapsed.TotalSeconds -ge $permit.permitSeconds) {
                throw 'The permission to open Setup expired.'
            }
            $result = Start-Process -FilePath $setup -ArgumentList '/NORESTART' -Wait -PassThru
            if ($result.ExitCode -ne 0) { throw "Managed Setup exited with code $($result.ExitCode)." }
            Assert-Publisher $app
            if ((File-Version (Get-Item -LiteralPath $app).VersionInfo) -ne [version]$package.version) {
                throw 'The exact approved signed version was not detected after Setup.'
            }
        } catch {
            Save-Result 'failed'
            Request-Update 'failed' $package | Out-Null
            throw
        }
        Save-Result 'succeeded'
        Request-Update 'succeeded' $package | Out-Null
        Write-Output 'Detected the exact approved signed version and reported success.'
    } finally {
        $lease.Dispose()
    }
} finally {
    $lock.Dispose()
}
