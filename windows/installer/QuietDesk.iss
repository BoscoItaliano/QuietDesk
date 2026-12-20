; QuietDesk Inno Setup 6 installer script (UTF-8 with BOM).
; Built via scripts/package-windows-installer.py for x64 and arm64.

#ifndef MyAppVersion
  #error MyAppVersion must be defined
#endif
#ifndef MyAppBuild
  #error MyAppBuild must be defined
#endif
#ifndef TargetArch
  #error TargetArch must be defined (x64 or arm64)
#endif
#ifndef BinaryPath
  #error BinaryPath must be defined
#endif
#ifndef OutputDir
  #error OutputDir must be defined
#endif
#ifndef RepoRoot
  #error RepoRoot must be defined
#endif

#ifdef ManagedServicePath
  #define AppExe "QuietDesk-Managed.exe"
  #define AppTitle "QuietDesk 受管版"
  #if Ver < 0x06050000
    #error Managed setup requires Inno Setup 6.5 or later
  #endif
#else
  #define AppExe "QuietDesk.exe"
  #define AppTitle "QuietDesk"
#endif

[Setup]
#if Defined(ManagedServicePath) || Defined(CodeSigning)
SignTool=managed
SignedUninstaller=yes
SignedUninstallerDir={#OutputDir}
#endif
#ifdef ManagedServicePath
AppId={{DC14E38B-0AEA-4711-9F83-CBB691E6AB6D}
DefaultDirName={commonpf}\QuietDesk Managed
DisableDirPage=yes
UsePreviousAppDir=no
PrivilegesRequired=admin
MinVersion=10.0
SetupMutex=Global\QuietDeskManagedSetup
OutputBaseFilename=QuietDesk-{#MyAppVersion}-Windows-{#TargetArch}-Managed-Setup
SetupLogging=yes
UninstallLogging=yes
#else
AppId={{8D6E4E92-7C2F-4B5A-9E3A-1F6D8B4C2A10}
DefaultDirName={autopf}\QuietDesk
PrivilegesRequired=lowest
PrivilegesRequiredOverridesAllowed=dialog
OutputBaseFilename=QuietDesk-{#MyAppVersion}-Windows-{#TargetArch}-Setup
#endif
AppName={#AppTitle}
AppVersion={#MyAppVersion}
AppVerName={#AppTitle} {#MyAppVersion} ({#TargetArch})
VersionInfoVersion={#MyAppVersion}.{#MyAppBuild}
VersionInfoProductName=QuietDesk
VersionInfoProductTextVersion={#MyAppVersion}
#ifdef ManagedServicePath
VersionInfoDescription=QuietDesk Managed Setup ({#TargetArch})
#else
VersionInfoDescription=QuietDesk 远程桌面安装程序
#endif
AppPublisher=QuietDesk
AppSupportURL=https://github.com/nXiaoK/QuietDesk
AppUpdatesURL=https://github.com/nXiaoK/QuietDesk/releases
DefaultGroupName={#AppTitle}
DisableProgramGroupPage=yes
LicenseFile={#RepoRoot}\LICENSE
OutputDir={#OutputDir}
SetupIconFile={#RepoRoot}\windows\app\resources\QuietDesk.ico
UninstallDisplayIcon={app}\{#AppExe}
UninstallDisplayName={#AppTitle}
Compression=lzma2/ultra64
SolidCompression=yes
WizardStyle=modern
CloseApplications=yes
RestartApplications=no
#if TargetArch == "arm64"
ArchitecturesAllowed=arm64
ArchitecturesInstallIn64BitMode=arm64
#elif TargetArch == "x64"
  #if Ver >= 0x06030000 && Defined(ManagedServicePath)
ArchitecturesAllowed=x64os
ArchitecturesInstallIn64BitMode=x64os
  #elif Ver >= 0x06030000
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
  #else
ArchitecturesAllowed=x64
ArchitecturesInstallIn64BitMode=x64
  #endif
#else
  #error Unsupported TargetArch (expected x64 or arm64)
#endif

[Languages]
Name: "chinesesimplified"; MessagesFile: "compiler:Default.isl"

[Messages]
SetupAppTitle=安装 QuietDesk
SetupWindowTitle=安装 - %1
UninstallAppTitle=卸载 QuietDesk
UninstallAppFullTitle=卸载 %1
WelcomeLabel1=欢迎使用 [name] 安装向导
#ifdef ManagedServicePath
WelcomeLabel2=本向导将为整台电脑安装 [name/ver]（{#TargetArch}）及本机状态服务。需要管理员批准。%n%n便携版和按用户安装可继续使用。相同 Windows 账户下请一次只运行一个版本，个人配对与连接记录沿用原有设置。
#else
WelcomeLabel2=本向导将在你的电脑上安装 [name/ver]（{#TargetArch}）。%n%n默认安装到当前用户目录，无需管理员权限，并支持后续在软件内直接检查与安装更新。%n%n选择为所有用户安装到默认的 Program Files 目录后，可在应用里启用开机无人值守。
#endif
ClickNext=点击“下一步”继续，或点击“取消”退出安装。
ButtonNext=下一步(&N) >
ButtonBack=< 上一步(&B)
ButtonInstall=安装(&I)
ButtonFinish=完成(&F)
ButtonCancel=取消
WizardLicense=许可协议
LicenseLabel=安装前请阅读以下 MIT 许可证说明。
LicenseLabel3=请阅读下列许可协议。必须接受协议条款后才能继续安装。
LicenseAccepted=我接受协议(&A)
LicenseNotAccepted=我不接受协议(&D)
WizardSelectDir=选择安装位置
SelectDirDesc=要将 [name] 安装到何处？
SelectDirLabel3=安装程序会将 [name] 安装到以下文件夹。
SelectDirBrowseLabel=若要继续，请点击“下一步”。若要选择其他文件夹，请点击“浏览”。
ButtonWizardBrowse=浏览(&R)...
WizardSelectTasks=选择附加任务
SelectTasksDesc=要执行哪些附加任务？
SelectTasksLabel2=请选择安装 [name] 时希望执行的附加任务，然后点击“下一步”。
WizardReady=准备安装
ReadyLabel1=安装程序已准备好在你的电脑上安装 [name]。
ReadyLabel2a=点击“安装”开始安装；如需查看或修改设置，请点击“上一步”。
WizardInstalling=正在安装
InstallingLabel=正在安装 [name]，请稍候...
FinishedHeadingLabel=[name] 安装向导已完成
FinishedLabelNoIcons=安装程序已在你的电脑上完成 [name] 的安装。
FinishedLabel=安装程序已在你的电脑上完成 [name] 的安装。可通过开始菜单或已选快捷方式启动应用。
ClickFinish=点击“完成”退出安装程序。
#ifdef ManagedServicePath
ConfirmUninstall=确定要卸载 %1 吗？卸载会移除本机受管服务和本机登记。各 Windows 账户的连接记录、配对和设置会保留，普通版可继续使用。
#else
ConfirmUninstall=确定要卸载 %1 吗？（已保存的连接记录与本机配对设置会保留在用户目录中，不会被删除。）
#endif
UninstalledAll=%1 已成功从你的电脑移除。

#ifndef ManagedServicePath
[Tasks]
Name: "desktopicon"; Description: "创建桌面快捷方式(&D)"; GroupDescription: "附加选项："; Flags: unchecked
Name: "autostart"; Description: "登录 Windows 后在后台启动 QuietDesk(&A)"; GroupDescription: "附加选项："; Flags: unchecked

#endif

[Files]
#ifdef ManagedServicePath
Source: "{#ManagedServicePath}"; Flags: dontcopy solidbreak
Source: "{#ManagedMachinePath}"; Flags: dontcopy
Source: "{#BinaryPath}"; Flags: dontcopy
#else
Source: "{#BinaryPath}"; DestDir: "{app}"; DestName: "{#AppExe}"; Flags: ignoreversion
#endif
Source: "{#ExtractFileDir(BinaryPath)}\LICENSE"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#RepoRoot}\windows\licenses\THIRD-PARTY-OPUS.txt"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#RepoRoot}\windows\licenses\THIRD-PARTY-MP4.txt"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{autoprograms}\{#AppTitle}"; Filename: "{app}\{#AppExe}"
#ifdef ManagedServicePath
Name: "{autoprograms}\QuietDesk 受管版更新"; Filename: "https://github.com/nXiaoK/QuietDesk/releases"
#endif
#ifndef ManagedServicePath
Name: "{autodesktop}\QuietDesk"; Filename: "{app}\QuietDesk.exe"; Tasks: desktopicon

[Registry]
Root: HKA; Subkey: "Software\Microsoft\Windows\CurrentVersion\Run"; ValueType: string; ValueName: "QuietDesk"; ValueData: """{app}\QuietDesk.exe"" --background"; Check: EnableAutostart
Root: HKA; Subkey: "Software\Microsoft\Windows\CurrentVersion\Run"; ValueType: none; ValueName: "QuietDesk"; Flags: deletevalue; Check: DisableAutostart

[UninstallDelete]
Type: files; Name: "{app}\.QuietDesk-update-backup-*.exe"

[Run]
Filename: "{app}\QuietDesk.exe"; Description: "立即启动 QuietDesk"; Flags: nowait postinstall shellexec skipifsilent

[Code]
const
  RunKey = 'Software\Microsoft\Windows\CurrentVersion\Run';
  Stopped = 1;
  StartPending = 2;
  StopPending = 3;
  Running = 4;

var
  TasksInitialized: Boolean;
  PausedImage, PreviousImage: String;
  InstallationCompleted: Boolean;

type
#if Ver >= 0x07000000
  TServiceHandle = THandle;
#else
  TServiceHandle = LongWord;
#endif
  TBootStatus = record
    ServiceType, CurrentState, ControlsAccepted, Win32ExitCode: Cardinal;
    ServiceSpecificExitCode, CheckPoint, WaitHint: Cardinal;
  end;

function CopyFileW(Source, Destination: String; FailIfExists: Boolean): Boolean;
  external 'CopyFileW@kernel32.dll stdcall';
function OpenSCManagerW(Machine, Database: TServiceHandle; Access: Cardinal): TServiceHandle;
  external 'OpenSCManagerW@advapi32.dll stdcall';
function OpenServiceW(Manager: TServiceHandle; Name: String; Access: Cardinal): TServiceHandle;
  external 'OpenServiceW@advapi32.dll stdcall';
function QueryServiceStatus(Service: TServiceHandle; var Status: TBootStatus): Boolean;
  external 'QueryServiceStatus@advapi32.dll stdcall';
function ControlService(Service: TServiceHandle; Control: Cardinal; var Status: TBootStatus): Boolean;
  external 'ControlService@advapi32.dll stdcall';
function StartServiceW(Service: TServiceHandle; Count: Cardinal; Args: TServiceHandle): Boolean;
  external 'StartServiceW@advapi32.dll stdcall';
function DeleteService(Service: TServiceHandle): Boolean;
  external 'DeleteService@advapi32.dll stdcall';
function CloseServiceHandle(Handle: TServiceHandle): Boolean;
  external 'CloseServiceHandle@advapi32.dll stdcall';

function OwnsBootService(const Image: String): Boolean;
var
  Command, Quoted: String;
begin
  Result := False;
  if not IsAdminInstallMode or (CompareText(Image, ExpandConstant('{commonpf}\QuietDesk\QuietDesk.exe')) <> 0) then
    Exit;
  if not RegQueryStringValue(HKLM, 'SYSTEM\CurrentControlSet\Services\QuietDeskUnattended', 'ImagePath', Command) then
    Exit;
  Command := Trim(Command) + ' ';
  StringChangeEx(Command, #9, ' ', True);
  Quoted := '"' + Image + '" ';
  Result := (CompareText(Copy(Command, 1, Length(Quoted)), Quoted) = 0) or
            (CompareText(Copy(Command, 1, Length(Image) + 1), Image + ' ') = 0);
end;

{ Recheck ImagePath while holding the service handle. The handle prevents
  another registration from taking this service name during the operation. }
function ChangeBootService(const Image: String; Resume, Remove: Boolean): Boolean;
var
  Manager, Service: TServiceHandle;
  Access: Cardinal;
  Status: TBootStatus;
  I: Integer;
  Sent: Boolean;
begin
  Result := False;
  Manager := OpenSCManagerW(0, 0, 1);
  if Manager = 0 then
    Exit;
  try
    Access := $0004; { SERVICE_QUERY_STATUS }
    if Resume then
      Access := Access or $0010
    else
      Access := Access or $0020;
    if Remove then
      Access := Access or $10000;
    Service := OpenServiceW(Manager, 'QuietDeskUnattended', Access);
    if Service = 0 then
      Exit;
    try
      Sent := False;
      for I := 1 to 150 do
      begin
        if not QueryServiceStatus(Service, Status) or not OwnsBootService(Image) then
          Exit;
        if Resume then
        begin
          if Status.CurrentState = Running then
          begin
            Result := True;
            Exit;
          end;
          if Status.CurrentState = Stopped then
          begin
            if Sent or not StartServiceW(Service, 0, 0) then
              Exit;
            Sent := True;
          end;
        end
        else if Status.CurrentState = Stopped then
        begin
          Result := True;
          if Remove then
            Result := DeleteService(Service);
          Exit;
        end
        else if not Sent and (Status.CurrentState <> StopPending) and (Status.CurrentState <> StartPending) then
        begin
          if not ControlService(Service, 1, Status) then
            Exit;
          Sent := True;
          if not Remove then
            PausedImage := Image;
        end;
        Sleep(200);
      end;
    finally
      CloseServiceHandle(Service);
    end;
  finally
    CloseServiceHandle(Manager);
  end;
end;

procedure ResumeBootService;
begin
  if PausedImage <> '' then
  begin
    if ChangeBootService(PausedImage, True, False) then
      PausedImage := ''
    else
      Log('Unable to restart QuietDeskUnattended. Check service ownership and status.');
  end;
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  Image: String;
begin
  Result := '';
  Image := ExpandConstant('{app}\QuietDesk.exe');
  if OwnsBootService(Image) then
  begin
    if not ChangeBootService(Image, False, False) then
    begin
      ResumeBootService;
      Result := '无法暂停开机无人值守服务。请稍后重试。';
      Exit;
    end;
    { Keep the previous image in the protected install directory until commit.
      Never restore a SYSTEM executable from a user-writable staging directory. }
    if (PausedImage <> '') and (PreviousImage = '') then
    begin
      { Discard any interrupted upgrade's backup before creating a fresh file. }
      DeleteFile(Image + '.unattended-backup');
      if CopyFileW(Image, Image + '.unattended-backup', True) then
        PreviousImage := Image + '.unattended-backup'
      else
      begin
        ResumeBootService;
        Result := '无法备份开机无人值守程序。请检查安装目录和可用磁盘空间。';
      end;
    end;
  end;
end;

procedure CurStepChanged(CurStep: TSetupStep);
begin
  if CurStep = ssPostInstall then
  begin
    InstallationCompleted := True;
    ResumeBootService;
  end;
end;

procedure DeinitializeSetup;
begin
  { Cancellation, failed installation or a failed first restart. }
  if (PreviousImage <> '') and not InstallationCompleted and (PausedImage <> '') then
    if OwnsBootService(PausedImage) then
      if not CopyFileW(PreviousImage, PausedImage, False) then
        Log('Could not restore the previous unattended executable.');
  ResumeBootService;
  if (PreviousImage <> '') and (PausedImage = '') then
    DeleteFile(PreviousImage);
  if PausedImage <> '' then
    SuppressibleMsgBox('开机无人值守服务未能重新启动。请检查服务状态。', mbError, MB_OK, IDOK);
end;

procedure RemoveBootService;
var
  Image, State: String;
  ExitCode: Integer;
begin
  if not IsAdminInstallMode then
    Exit;
  Image := ExpandConstant('{app}\QuietDesk.exe');
  State := ExpandConstant('{app}\UnattendedState');
  { The profile can outlive registration. Never elevate an executable from
    a custom installation directory, which may be writable by other users. }
  if DirExists(State) and FileExists(Image) and
     (CompareText(Image, ExpandConstant('{commonpf}\QuietDesk\QuietDesk.exe')) = 0) then
    Exec(Image, '--unattended-setup disable', ExpandConstant('{app}'), SW_HIDE, ewWaitUntilTerminated, ExitCode);
  { The account helper may fail or the executable may be missing. }
  if OwnsBootService(Image) then
    if not ChangeBootService(Image, False, True) then
      RaiseException('无法移除开机无人值守服务。请检查服务状态后重试卸载。');
  DeleteFile(Image + '.unattended-backup');
  if DirExists(State) then
    if not DelTree(State, True, True, True) then
      RaiseException('无法清除开机无人值守状态。请关闭占用目录的程序后重试卸载。');
end;

function OwnsStartup: Boolean;
var
  Command, Exe: String;
begin
  Exe := ExpandConstant('{app}\QuietDesk.exe');
  Result := RegQueryStringValue(HKA, RunKey, 'QuietDesk', Command) and
    ((CompareText(Command, Exe) = 0) or (CompareText(Command, '"' + Exe + '"') = 0) or
     (CompareText(Command, '"' + Exe + '" --background') = 0));
end;

function ExplicitTasks: Boolean;
var
  I: Integer;
begin
  Result := True;
  for I := 1 to ParamCount do
    if (Pos('/TASKS=', Uppercase(ParamStr(I))) = 1) or (Pos('/MERGETASKS=', Uppercase(ParamStr(I))) = 1) then
      Exit;
  Result := False;
end;

procedure CurPageChanged(CurPageID: Integer);
begin
  if (CurPageID = wpSelectTasks) and not TasksInitialized and not ExplicitTasks then
  begin
    TasksInitialized := True;
    if OwnsStartup then
      WizardSelectTasks('autostart')
    else
      WizardSelectTasks('!autostart');
  end;
end;

function EnableAutostart: Boolean;
begin
  { The in-app updater runs silently. Its saved installer tasks can predate a change in Settings. }
  if WizardSilent and not ExplicitTasks then
    Result := OwnsStartup
  else
    Result := WizardIsTaskSelected('autostart');
end;

function DisableAutostart: Boolean;
begin
  Result := not EnableAutostart and OwnsStartup;
end;

procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
begin
  if CurUninstallStep = usUninstall then
    RemoveBootService;
  if (CurUninstallStep = usUninstall) and OwnsStartup then
    RegDeleteValue(HKA, RunKey, 'QuietDesk');
end;

#else
[UninstallDelete]
Type: files; Name: "{app}\QuietDesk-Managed.exe"
Type: files; Name: "{app}\QuietDeskMachine.exe"
Type: files; Name: "{app}\QuietDeskManagedService.exe"
Type: files; Name: "{app}\.managed-update\*"
Type: dirifempty; Name: "{app}\.managed-update"
Type: dirifempty; Name: "{app}"

[Code]
const
  ManagedServiceKey = 'SYSTEM\CurrentControlSet\Services\QuietDeskManaged';
  ManagedUninstallKey = 'SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\{DC14E38B-0AEA-4711-9F83-CBB691E6AB6D}_is1';
  ManagedSetupKey = 'SOFTWARE\QuietDesk\ManagedSetup';
  UserRunKey = 'Software\Microsoft\Windows\CurrentVersion\Run';
  ManagedServiceExe = 'QuietDeskManagedService.exe';
  ManagedWorkerExe = 'QuietDeskMachine.exe';
  PackageAppExe = 'QuietDesk.exe';
  ManagedInstallFailed = '受管安装未完成。请查看安装日志，关闭所有 Windows 会话中的受管版桌面程序，再运行同一签名安装包恢复或重试。';

var
  ServiceInstallFailed: Boolean;
  FirstInstallMarked: Boolean;
  PreviousDisplayVersion: String;
#if Ver >= 0x07000000
  LifecycleMutex: THandle;
#else
  LifecycleMutex: LongWord;
#endif

function GetFileAttributesW(FileName: String): Cardinal;
  external 'GetFileAttributesW@kernel32.dll stdcall';

#if Ver >= 0x07000000
function CreateMutexW(Attributes: NativeUInt; InitialOwner: Boolean; Name: String): THandle;
#else
function CreateMutexW(Attributes: LongWord; InitialOwner: Boolean; Name: String): LongWord;
#endif
  external 'CreateMutexW@kernel32.dll stdcall';

#if Ver >= 0x07000000
function WaitForSingleObject(Handle: THandle; Timeout: Cardinal): Cardinal;
#else
function WaitForSingleObject(Handle: LongWord; Timeout: Cardinal): Cardinal;
#endif
  external 'WaitForSingleObject@kernel32.dll stdcall';

#if Ver >= 0x07000000
function CloseHandle(Handle: THandle): Boolean;
#else
function CloseHandle(Handle: LongWord): Boolean;
#endif
  external 'CloseHandle@kernel32.dll stdcall';

function AcquireLifecycleMutex: Boolean;
var
  WaitResult: Cardinal;
begin
  Result := True;
  if LifecycleMutex <> 0 then
    Exit;
  Result := False;
  LifecycleMutex := CreateMutexW(0, False, 'Global\QuietDeskManagedLifecycle');
  if LifecycleMutex = 0 then
    Exit;
  WaitResult := WaitForSingleObject(LifecycleMutex, 0);
  Result := (WaitResult = 0) or (WaitResult = $80);
  if not Result then
  begin
    CloseHandle(LifecycleMutex);
    LifecycleMutex := 0;
  end;
end;

function SetEnvironmentVariableW(Name, Value: String): Boolean;
  external 'SetEnvironmentVariableW@kernel32.dll stdcall';

function PlainPath(const Path: String; AllowMissing: Boolean): Boolean;
var
  Attributes: Cardinal;
  Error: Integer;
begin
  Attributes := GetFileAttributesW(Path);
  Error := DLLGetLastError;
  if Attributes = $FFFFFFFF then
    Result := AllowMissing and ((Error = 2) or (Error = 3))
  else
    Result := (Attributes and $400) = 0;
end;

function ManagedPathIsSafe: Boolean;
var
  ProgramFiles, Target: String;
begin
  ProgramFiles := ExpandConstant('{commonpf}');
  Target := ExpandConstant('{app}');
  Result := (CompareText(Target, AddBackslash(ProgramFiles) + 'QuietDesk Managed') = 0) and
    PlainPath(ProgramFiles, False) and PlainPath(Target, True) and
    PlainPath(AddBackslash(Target) + '{#AppExe}', True) and
    PlainPath(AddBackslash(Target) + ManagedServiceExe, True) and
    PlainPath(AddBackslash(Target) + ManagedWorkerExe, True) and
    PlainPath(AddBackslash(Target) + '.managed-update', True);
end;

function VerifyPublisher(const FileName: String): Boolean;
var
  ExitCode: Integer;
  Command, PowerShell: String;
begin
  Result := False;
  if not SetEnvironmentVariableW('QUIETDESK_VERIFY_INSTALLER_FILE', FileName) then
    Exit;
  PowerShell := ExpandConstant('{sys}\WindowsPowerShell\v1.0\powershell.exe');
  Command := '-NoLogo -NoProfile -NonInteractive -Command "' +
    '$ErrorActionPreference = ''Stop''; ' +
    '$env:PSModulePath = $PSHOME + ''\Modules''; ' +
    '$s = Microsoft.PowerShell.Security\Get-AuthenticodeSignature -LiteralPath $env:QUIETDESK_VERIFY_INSTALLER_FILE; ' +
    'if ($s.Status -ne ''Valid'' -or $s.SignatureType -ne ''Authenticode'' -or ' +
    '$s.SignerCertificate.Thumbprint -ne ''{#ManagedPublisher}'' -or !$s.TimeStamperCertificate) { exit 1 }"';
  if Exec(PowerShell, Command, ExtractFileDir(PowerShell), SW_HIDE, ewWaitUntilTerminated, ExitCode) then
    Result := ExitCode = 0;
  Log('Managed publisher verification ' + ExtractFileName(FileName) + ': ' + IntToStr(ExitCode));
end;

function RunServiceSetup(const Directory, Operation: String): Boolean;
var
  ExitCode: Integer;
  Detail: AnsiString;
begin
  if not Exec(AddBackslash(Directory) + ManagedServiceExe, Operation, Directory,
              SW_HIDE, ewWaitUntilTerminated, ExitCode) then
  begin
    Log('Could not execute service setup ' + Operation + ': ' + SysErrorMessage(ExitCode));
    Result := False;
    Exit;
  end;
  Log('Service setup ' + Operation + ' exited with code ' + IntToStr(ExitCode));
  Result := ExitCode = 0;
  if not Result and (Directory = ExpandConstant('{tmp}')) and
     LoadStringFromFile(AddBackslash(Directory) + 'managed-setup-error.txt', Detail) then
    Log(String(Detail));
end;

function VerifyUpgrade(const Target: String): Boolean;
var
  DesktopVersion, ServiceVersion, NewVersion, DesktopProduct, NewProduct: Int64;
  Major, Minor, Revision, OldBuild, NewBuild: Word;
begin
  Result := False;
  if not (VerifyPublisher(Target + '{#AppExe}') and
          VerifyPublisher(Target + ManagedServiceExe) and
          VerifyPublisher(Target + ManagedWorkerExe)) then
    Exit;
  if not (GetPackedVersion(Target + '{#AppExe}', DesktopVersion) and
          GetPackedVersion(Target + ManagedServiceExe, ServiceVersion) and
          GetPackedVersion(ExpandConstant('{tmp}\') + '{#AppExe}', NewVersion)) then
    Exit;
  UnpackVersionComponents(DesktopVersion, Major, Minor, Revision, OldBuild);
  DesktopProduct := PackVersionComponents(Major, Minor, Revision, 0);
  UnpackVersionComponents(NewVersion, Major, Minor, Revision, NewBuild);
  NewProduct := PackVersionComponents(Major, Minor, Revision, 0);
  Result := SamePackedVersion(DesktopVersion, ServiceVersion) and
    (SamePackedVersion(NewVersion, DesktopVersion) or
     ((ComparePackedVersion(NewProduct, DesktopProduct) > 0) and (NewBuild > OldBuild)));
  if not Result then
    Log('Rejected downgrade or inconsistent managed version/build.');
end;

procedure RegisterExtraCloseApplicationsResources;
begin
#if Ver >= 0x07000000
  RegisterExtraCloseApplicationsResource(ExpandConstant('{app}\{#AppExe}'));
#else
  RegisterExtraCloseApplicationsResource(Is64BitInstallMode, ExpandConstant('{app}\{#AppExe}'));
#endif
end;

function KnownInstallTarget(const Target: String): Boolean;
var
  PendingPublisher: String;
begin
  Result := RegKeyExists(HKLM64, ManagedUninstallKey);
  if Result or RegKeyExists(HKLM, ManagedServiceKey) then
    Exit;
  Result := not DirExists(Target);
  if Result then
    Exit;
  { Before uninstall registration, Setup can create its directory and ancillary files.
    The service helper only publishes its own files after registration. }
  Result := RegQueryStringValue(HKLM64, ManagedSetupKey, 'FirstInstallPublisher', PendingPublisher) and
    (CompareText(PendingPublisher, '{#ManagedPublisher}') = 0) and
    not FileExists(Target + '{#AppExe}') and not FileExists(Target + ManagedServiceExe) and
    not FileExists(Target + ManagedWorkerExe) and not DirExists(Target + 'MachineState') and
    not DirExists(Target + '.managed-update');
end;

procedure ClearFirstInstallMarker;
begin
  RegDeleteValue(HKLM64, ManagedSetupKey, 'FirstInstallPublisher');
  RegDeleteKeyIfEmpty(HKLM64, ManagedSetupKey);
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  Target, Staging: String;
begin
  Result := '另一个受管安装或卸载正在进行，请稍后重试。';
  if not AcquireLifecycleMutex then
    Exit;
  Result := '受管版必须安装到系统 Program Files 下的 QuietDesk Managed 文件夹。';
  if not ManagedPathIsSafe then
    Exit;
  Result := '无法验证受管安装包的发布者或文件完整性。请重新下载官方签名安装包。';
  if not VerifyPublisher(ExpandConstant('{srcexe}')) then
    Exit;

  Staging := ExpandConstant('{tmp}\');
  if not FileExists(Staging + '{#AppExe}') then
  begin
    ExtractTemporaryFile(PackageAppExe);
    if not RenameFile(Staging + PackageAppExe, Staging + '{#AppExe}') then
      Exit;
  end;
  if not FileExists(Staging + ManagedServiceExe) then
    ExtractTemporaryFile(ManagedServiceExe);
  if not FileExists(Staging + ManagedWorkerExe) then
    ExtractTemporaryFile(ManagedWorkerExe);
  if (CompareText(GetSHA256OfFile(Staging + '{#AppExe}'), '{#ManagedAppHash}') <> 0) or
     (CompareText(GetSHA256OfFile(Staging + ManagedServiceExe), '{#ManagedServiceHash}') <> 0) or
     (CompareText(GetSHA256OfFile(Staging + ManagedWorkerExe), '{#ManagedMachineHash}') <> 0) then
    Exit;

  Target := ExpandConstant('{app}\');
  Result := '发现已有安装目录或同名服务，但无法确认它属于 QuietDesk 受管版。请联系管理员检查。';
  if not KnownInstallTarget(Target) then
    Exit;
  Result := ManagedInstallFailed;
  if not RunServiceSetup(ExpandConstant('{tmp}'), '--setup-recover') then
    Exit;
  Result := '无法验证现有受管版的发布者或版本。安装程序只接受匹配发布者的同构建修复或较新版本。';
  if RegKeyExists(HKLM, ManagedServiceKey) then
  begin
    if not VerifyUpgrade(Target) then
      Exit;
    RegQueryStringValue(HKLM64, ManagedUninstallKey, 'DisplayVersion', PreviousDisplayVersion);
  end
  else if FileExists(Target + '{#AppExe}') or FileExists(Target + ManagedServiceExe) or
          FileExists(Target + ManagedWorkerExe) or DirExists(Target + 'MachineState') then
  begin
    Result := '发现没有匹配服务注册的受管文件。请从“已安装的应用”卸载旧版或让管理员检查。';
    Exit;
  end;
  { The unattended service and its host run from the desktop executable. Restart Manager
    cannot close them, so stop the service before Setup looks for files in use. }
  Result := '无法暂停开机无人值守服务。请稍后重试。';
  if not RunServiceSetup(ExpandConstant('{tmp}'), '--setup-pause-unattended') then
    Exit;
  if not RegKeyExists(HKLM64, ManagedUninstallKey) then
  begin
    Result := '无法登记受管版首次安装的恢复状态。';
    if not RegWriteStringValue(HKLM64, ManagedSetupKey, 'FirstInstallPublisher', '{#ManagedPublisher}') then
      Exit;
    FirstInstallMarked := True;
  end;
  Result := '';
end;

procedure DeinitializeSetup;
begin
  { Also runs when Setup stops early, so a failed upgrade does not leave the computer unreachable. }
  if FileExists(ExpandConstant('{tmp}\unattended-paused')) then
    RunServiceSetup(ExpandConstant('{tmp}'), '--setup-resume-unattended');
  if FirstInstallMarked and not DirExists(ExpandConstant('{app}')) then
    ClearFirstInstallMarker;
end;

procedure CurStepChanged(CurStep: TSetupStep);
begin
  if CurStep = ssPostInstall then
  begin
    ServiceInstallFailed := not RunServiceSetup(ExpandConstant('{tmp}'), '--setup-apply');
    if ServiceInstallFailed and (PreviousDisplayVersion <> '') then
      RegWriteStringValue(HKLM64, ManagedUninstallKey, 'DisplayVersion', PreviousDisplayVersion);
    if RegKeyExists(HKLM64, ManagedUninstallKey) then
      ClearFirstInstallMarker;
  end;
end;

procedure CurPageChanged(CurPageID: Integer);
begin
  if (CurPageID = wpFinished) and ServiceInstallFailed then
  begin
    WizardForm.FinishedHeadingLabel.Caption := '受管安装未完成';
    WizardForm.FinishedLabel.Caption := ManagedInstallFailed;
  end;
end;

function GetCustomSetupExitCode: Integer;
begin
  Result := 0;
  if ServiceInstallFailed then
    Result := 20;
end;

procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
var
  StartupCommand: String;
  ExitCode: Integer;
begin
  if CurUninstallStep = usUninstall then
  begin
    if not AcquireLifecycleMutex then
      RaiseException('另一个受管安装或卸载正在进行，请稍后重试。');
    if not ManagedPathIsSafe or FileExists(ExpandConstant('{app}\.managed-update\pending.json')) then
      RaiseException('安装状态需要恢复。请先运行签名的受管版安装包，再重试卸载。');
    { Best effort: removes this computer from the account's devices. The service helper
      deletes the local sign-in either way. }
    if DirExists(ExpandConstant('{app}\UnattendedState')) then
      Exec(ExpandConstant('{app}\{#AppExe}'), '--unattended-setup disable', ExpandConstant('{app}'),
           SW_HIDE, ewWaitUntilTerminated, ExitCode);
    if (FileExists(ExpandConstant('{app}\' + ManagedServiceExe)) or RegKeyExists(HKLM, ManagedServiceKey)) and
       not RunServiceSetup(ExpandConstant('{app}'), '--uninstall') then
      RaiseException('无法停止或移除受管服务。安装文件已保留，请让管理员处理服务冲突后重试卸载。');
    { Only this user's exact opt-in. Other editions and Windows profiles are independent. }
    if RegQueryStringValue(HKCU, UserRunKey, 'QuietDesk', StartupCommand) and
       (CompareText(StartupCommand, ExpandConstant('"{app}\QuietDesk-Managed.exe" --background')) = 0) then
      RegDeleteValue(HKCU, UserRunKey, 'QuietDesk');
  end;
  if CurUninstallStep = usPostUninstall then
    ClearFirstInstallMarker;
end;
#endif
