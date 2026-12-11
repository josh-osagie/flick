; Flick Windows Installer (Inno Setup 6)
; Compiles apps/desktop/backend/bin/flick.exe into Flick-Setup.exe.
;
; Preprocessor overrides:
;   /DAppVersion=0.1.0
;   /DAppURL=https://your-domain.com
;   /DBinaryPath=..\backend\bin\flick.exe
;   /DOutputDir=..\backend\bin

#ifndef AppVersion
  #define AppVersion "0.1.0"
#endif

#ifndef BinaryPath
  #define BinaryPath "..\backend\bin\flick.exe"
#endif

#ifndef OutputDir
  #define OutputDir "..\backend\bin"
#endif

#ifndef AppURL
  #define AppURL "https://github.com/josh-osagie/flick"
#endif

#define AppName "Flick"
#define AppPublisher "Flick"
#define AppExeName "flick.exe"
; Must match apps/desktop/backend/internal/instance/instance.go (LockName)
#define AppMutexName "Local\Flick.Daemon.SingleInstance"
; Must match apps/desktop/backend/internal/tray/autostart_windows.go
#define AutoStartSubKey "Software\Microsoft\Windows\CurrentVersion\Run"
#define AutoStartValueName "Flick"
#define FirewallRuleTCP "Flick LAN Sync (TCP 41731)"
#define FirewallRuleUDP "Flick LAN Discovery (UDP 41731)"

[Setup]
AppId={{B4A8D9F2-6E31-4C7A-9F12-5D8E3B7A2C19}
AppName={#AppName}
AppVersion={#AppVersion}
AppVerName={#AppName} {#AppVersion}
AppPublisher={#AppPublisher}
AppPublisherURL={#AppURL}
AppSupportURL={#AppURL}
AppUpdatesURL={#AppURL}
DefaultDirName={autopf}\{#AppName}
DefaultGroupName={#AppName}
DisableProgramGroupPage=yes
; Admin privileges are required to add/remove Windows Firewall rules via netsh.
PrivilegesRequired=admin
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
Compression=lzma2
SolidCompression=yes
WizardStyle=modern
CloseApplications=yes
CloseApplicationsFilter=*.exe
RestartApplications=no
UninstallDisplayIcon={app}\{#AppExeName}
UninstallDisplayName={#AppName}
OutputDir={#OutputDir}
OutputBaseFilename=Flick-Setup

[Languages]
Name: "english"; MessagesFile: "compiler:Default.isl"

[Tasks]
Name: "autostart"; Description: "Start {#AppName} automatically when Windows starts"; GroupDescription: "Startup options:"
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"; GroupDescription: "{cm:AdditionalIcons}"; Flags: unchecked

[Files]
Source: "{#BinaryPath}"; DestDir: "{app}"; DestName: "{#AppExeName}"; Flags: ignoreversion

[Icons]
Name: "{autoprograms}\{#AppName}"; Filename: "{app}\{#AppExeName}"
Name: "{autodesktop}\{#AppName}"; Filename: "{app}\{#AppExeName}"; Tasks: desktopicon

[Registry]
; Matches autostart_windows.go so the system tray "Start with Windows" toggle stays in sync.
Root: HKCU; Subkey: "{#AutoStartSubKey}"; ValueType: string; ValueName: "{#AutoStartValueName}"; ValueData: """{app}\{#AppExeName}"" --background"; Flags: uninsdeletevalue; Tasks: autostart

[Run]
; Replace any stale firewall rules cleanly on upgrade; Private profile only (never Public).
Filename: "{sys}\netsh.exe"; Parameters: "advfirewall firewall delete rule name=""{#FirewallRuleTCP}"""; StatusMsg: "Configuring Windows Firewall..."; Flags: runhidden
Filename: "{sys}\netsh.exe"; Parameters: "advfirewall firewall add rule name=""{#FirewallRuleTCP}"" dir=in action=allow protocol=TCP localport=41731 program=""{app}\{#AppExeName}"" profile=private enable=yes"; StatusMsg: "Configuring Windows Firewall..."; Flags: runhidden
Filename: "{sys}\netsh.exe"; Parameters: "advfirewall firewall delete rule name=""{#FirewallRuleUDP}"""; StatusMsg: "Configuring Windows Firewall..."; Flags: runhidden
Filename: "{sys}\netsh.exe"; Parameters: "advfirewall firewall add rule name=""{#FirewallRuleUDP}"" dir=in action=allow protocol=UDP localport=41731 program=""{app}\{#AppExeName}"" profile=private enable=yes"; StatusMsg: "Configuring Windows Firewall..."; Flags: runhidden
Filename: "{app}\{#AppExeName}"; Description: "{cm:LaunchProgram,{#StringChange(AppName, '&', '&&')}}"; Flags: nowait postinstall skipifsilent runasoriginaluser

[UninstallRun]
Filename: "{sys}\netsh.exe"; Parameters: "advfirewall firewall delete rule name=""{#FirewallRuleTCP}"""; Flags: runhidden; RunOnceId: "RemoveFlickFirewallTCP"
Filename: "{sys}\netsh.exe"; Parameters: "advfirewall firewall delete rule name=""{#FirewallRuleUDP}"""; Flags: runhidden; RunOnceId: "RemoveFlickFirewallUDP"

[Code]
procedure StopRunningFlick();
var
  ResultCode: Integer;
  Attempts: Integer;
begin
  // Try graceful WM_CLOSE first so flick.exe can clean up its tray icon.
  Exec(ExpandConstant('{sys}\taskkill.exe'), '/IM {#AppExeName} /T', '', SW_HIDE, ewWaitUntilTerminated, ResultCode);

  Attempts := 0;
  while CheckForMutexes('{#AppMutexName}') and (Attempts < 10) do
  begin
    Sleep(150);
    Attempts := Attempts + 1;
  end;

  // Ensure any lingering process releases the binary lock before replace/delete.
  Exec(ExpandConstant('{sys}\taskkill.exe'), '/F /IM {#AppExeName} /T', '', SW_HIDE, ewWaitUntilTerminated, ResultCode);

  Attempts := 0;
  while CheckForMutexes('{#AppMutexName}') and (Attempts < 20) do
  begin
    Sleep(150);
    Attempts := Attempts + 1;
  end;
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
begin
  StopRunningFlick();
  Result := '';
end;

procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
begin
  if CurUninstallStep = usUninstall then
  begin
    StopRunningFlick();
    // Remove HKCU Run entry even if "Start with Windows" was enabled later via the tray menu.
    // %APPDATA%\flick (paired devices, identity, history) is intentionally left intact.
    RegDeleteValue(HKCU, '{#AutoStartSubKey}', '{#AutoStartValueName}');
  end;
end;
