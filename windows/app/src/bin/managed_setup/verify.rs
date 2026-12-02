use super::Result;
use super::payload::{APP, PAYLOAD, SERVICE, WORKER, next};
use quietdesk_core::update::{IMAGE_SUBSYSTEM_WINDOWS_GUI, TargetArch, inspect_pe};
use std::ffi::OsString;
use std::os::windows::ffi::OsStringExt;
use std::os::windows::process::CommandExt;
use std::path::{Path, PathBuf};
use std::process::Command;
use windows::Win32::System::SystemInformation::GetSystemDirectoryW;
use windows::Win32::System::Threading::CREATE_NO_WINDOW;

const TRUST_CHECK: &str = r#"
$ErrorActionPreference = 'Stop'
$env:PSModulePath = $PSHOME + '\Modules'
function Publisher($path) {
    $s = Microsoft.PowerShell.Security\Get-AuthenticodeSignature -LiteralPath $path
    if ($s.Status -ne 'Valid' -or $s.SignatureType -ne 'Authenticode' -or !$s.TimeStamperCertificate) {
        throw 'A managed executable failed Authenticode trust or timestamp verification.'
    }
    return $s.SignerCertificate.Thumbprint
}
function FileBuild($path) {
    $f = [System.Diagnostics.FileVersionInfo]::GetVersionInfo($path)
    return [version]::new($f.FileMajorPart, $f.FileMinorPart, $f.FileBuildPart, $f.FilePrivatePart)
}
$signer = Publisher $env:QD_SETUP_HELPER
foreach ($file in @($env:QD_SETUP_APP, $env:QD_SETUP_SERVICE, $env:QD_SETUP_WORKER)) {
    if ((Publisher $file) -ne $signer) { throw 'The managed payload publishers do not match.' }
}
$new = FileBuild $env:QD_SETUP_APP
if ($new -ne (FileBuild $env:QD_SETUP_SERVICE)) { throw 'The candidate versions do not match.' }
if ($env:QD_SETUP_UPGRADE -eq '1') {
    if ((Publisher $env:QD_SETUP_CURRENT_APP) -ne $signer) { throw 'The installed publisher differs.' }
    $old = FileBuild $env:QD_SETUP_CURRENT_APP
    if ($old -ne (FileBuild $env:QD_SETUP_CURRENT_SERVICE)) { throw 'The installed versions do not match.' }
    if ($new -ne $old -and ($new.ToString(3) -eq $old.ToString(3) -or $new -le $old -or $new.Revision -le $old.Revision)) {
        throw 'The managed package would downgrade the version or build.'
    }
}
"#;

pub(super) fn candidate(root: &Path, transaction: &Path, helper: &Path, upgrade: bool) -> Result<()> {
    let arch = TargetArch::current().ok_or("Unsupported managed installer architecture")?;
    for name in PAYLOAD {
        let path = next(transaction, name);
        let (machine, subsystem, pe32_plus) = inspect_pe(&std::fs::read(path)?)?;
        let expected_subsystem = if name == WORKER { 3 } else { IMAGE_SUBSYSTEM_WINDOWS_GUI };
        if !pe32_plus || machine != arch.pe_machine() || subsystem != expected_subsystem {
            return Err(format!("Unexpected architecture or subsystem for {name}").into());
        }
    }

    // The helper also accepts commands at a Windows shell. Verify the actual
    // files under Program Files before giving them the installed service path.
    let mut directory = [0; 260];
    let length = unsafe { GetSystemDirectoryW(Some(&mut directory)) } as usize;
    if length == 0 || length >= directory.len() {
        return Err("Unable to locate Windows PowerShell".into());
    }
    let system = PathBuf::from(OsString::from_wide(&directory[..length]));
    let output = Command::new(system.join(r"WindowsPowerShell\v1.0\powershell.exe"))
        .args(["-NoLogo", "-NoProfile", "-NonInteractive", "-Command", TRUST_CHECK])
        .current_dir(&system)
        .env("QD_SETUP_HELPER", helper)
        .env("QD_SETUP_APP", next(transaction, APP))
        .env("QD_SETUP_SERVICE", next(transaction, SERVICE))
        .env("QD_SETUP_WORKER", next(transaction, WORKER))
        .env("QD_SETUP_CURRENT_APP", root.join(APP))
        .env("QD_SETUP_CURRENT_SERVICE", root.join(SERVICE))
        .env("QD_SETUP_UPGRADE", if upgrade { "1" } else { "0" })
        .creation_flags(CREATE_NO_WINDOW.0)
        .output()?;
    if !output.status.success() {
        let details = String::from_utf8_lossy(&output.stderr);
        return Err(format!("Managed payload verification failed: {}", details.trim()).into());
    }
    Ok(())
}
