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
VersionInfoDescription=QuietDesk 远程桌面安装程序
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
WelcomeLabel2=本向导将在你的电脑上安装 [name/ver]（{#TargetArch}）。%n%n默认安装到当前用户目录，无需管理员权限，并支持后续在软件内直接检查与安装更新。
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
ConfirmUninstall=确定要卸载 %1 吗？（已保存的连接记录与本机配对设置会保留在用户目录中，不会被删除。）
UninstalledAll=%1 已成功从你的电脑移除。

#ifndef ManagedServicePath
[Tasks]
Name: "desktopicon"; Description: "创建桌面快捷方式(&D)"; GroupDescription: "附加选项："; Flags: unchecked
Name: "autostart"; Description: "登录 Windows 后自动启动 QuietDesk(&A)"; GroupDescription: "附加选项："; Flags: unchecked

#endif

[Files]
#ifdef ManagedServicePath
Source: "{#ManagedServicePath}"; DestDir: "{app}"; DestName: "QuietDeskManagedService.exe"; Flags: ignoreversion
Source: "{#ManagedMachinePath}"; DestDir: "{app}"; DestName: "QuietDeskMachine.exe"; Flags: ignoreversion
#endif
Source: "{#BinaryPath}"; DestDir: "{app}"; DestName: "{#AppExe}"; Flags: ignoreversion
Source: "{#ExtractFileDir(BinaryPath)}\LICENSE"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#RepoRoot}\windows\licenses\THIRD-PARTY-OPUS.txt"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#RepoRoot}\windows\licenses\THIRD-PARTY-MP4.txt"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{autoprograms}\{#AppTitle}"; Filename: "{app}\{#AppExe}"
#ifndef ManagedServicePath
Name: "{autodesktop}\QuietDesk"; Filename: "{app}\QuietDesk.exe"; Tasks: desktopicon

[Registry]
Root: HKA; Subkey: "Software\Microsoft\Windows\CurrentVersion\Run"; ValueType: string; ValueName: "QuietDesk"; ValueData: """{app}\QuietDesk.exe"""; Flags: uninsdeletevalue; Tasks: autostart

[UninstallDelete]
Type: files; Name: "{app}\.QuietDesk-update-backup-*.exe"

[Run]
Filename: "{app}\QuietDesk.exe"; Description: "立即启动 QuietDesk"; Flags: nowait postinstall skipifsilent

#else
[Code]
const
  ManagedServiceKey = 'SYSTEM\CurrentControlSet\Services\QuietDeskManaged';
  ManagedInstallFailed = '无法配置或启动受管服务。请检查 Windows 服务和安装日志，再从“已安装的应用”卸载受管版后重试。';

var
  ServiceInstallFailed: Boolean;

function GetFileAttributesW(FileName: String): Cardinal;
  external 'GetFileAttributesW@kernel32.dll stdcall';

function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  Target, ProgramFiles: String;
  Attributes: Cardinal;
begin
  Result := '';
  ProgramFiles := ExpandConstant('{commonpf}');
  Target := AddBackslash(ProgramFiles) + 'QuietDesk Managed';
  Attributes := GetFileAttributesW(ProgramFiles);
  if (CompareText(ExpandConstant('{app}'), Target) <> 0) or
     (Attributes = $FFFFFFFF) or ((Attributes and $400) <> 0) then
  begin
    Result := '受管版必须安装到系统 Program Files 下的 QuietDesk Managed 文件夹。';
    Exit;
  end;
  Attributes := GetFileAttributesW(Target);
  if (Attributes <> $FFFFFFFF) or (DLLGetLastError <> 2) or RegKeyExists(HKLM, ManagedServiceKey) then
    Result := '发现已有受管安装、安装目录或同名服务。请让管理员卸载现有受管版或检查冲突，再重新运行安装。普通版和便携版可继续使用。';
end;

function RunServiceSetup(const Operation: String): Boolean;
var
  ExitCode: Integer;
begin
  if not Exec(ExpandConstant('{app}\QuietDeskManagedService.exe'), Operation, ExpandConstant('{app}'),
              SW_HIDE, ewWaitUntilTerminated, ExitCode) then
  begin
    Log('Could not execute service setup ' + Operation + ': ' + SysErrorMessage(ExitCode));
    Result := False;
    Exit;
  end;
  Log('Service setup ' + Operation + ' exited with code ' + IntToStr(ExitCode));
  Result := ExitCode = 0;
end;

procedure CurStepChanged(CurStep: TSetupStep);
begin
  if CurStep = ssPostInstall then
    ServiceInstallFailed := not RunServiceSetup('--install');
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
begin
  if CurUninstallStep = usUninstall then
    if not RunServiceSetup('--uninstall') then
      RaiseException('无法停止或移除受管服务。安装文件已保留，请让管理员处理服务冲突后重试卸载。');
end;
#endif
