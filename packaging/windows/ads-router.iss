; Inno Setup installer for the ADS Router (TwinCAT ADS protocol in Go).
; Compiled by the release pipeline (windows-installer job):
;   iscc /DMyAppVersion=<version> packaging\windows\ads-router.iss
; The job places ads-router.exe next to this script before compiling;
; the result lands in packaging/windows/Output/.

#define MyAppName "ADS Router"
#define MyAppExeName "ads-router.exe"
#ifndef MyAppVersion
  #define MyAppVersion "0.0.0"
#endif

[Setup]
; AppId is stable across releases so upgrades replace the install.
AppId={{9D32182B-604F-48CA-8188-BDBA85C9043C}
AppName={#MyAppName}
AppVersion={#MyAppVersion}
VersionInfoVersion={#MyAppVersion}
AppPublisher=Peter Zerlauth
AppPublisherURL=https://github.com/PeterZerlauth/TwinCAT
DefaultDirName={autopf}\ADS Router
UninstallDisplayIcon={app}\ads-router.exe
OutputDir=Output
OutputBaseFilename=ads-router-setup
Compression=lzma2
SolidCompression=yes
; Service registration needs admin rights.
PrivilegesRequired=admin
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible

[Languages]
Name: "english"; MessagesFile: "compiler:Default.isl"

[Tasks]
Name: "service"; Description: "Install and start the ADS Router Windows service (starts on boot, restarts on crash)"; Flags: unchecked

[Files]
; The router binary; the pipeline builds it into this directory.
Source: "ads-router.exe"; DestDir: "{app}"; Flags: ignoreversion
; Default zero-config JSON. Kept on upgrade so user edits survive.
Source: "..\config.json"; DestDir: "{app}"; DestName: "config.json"; Flags: onlyifdoesntexist
Source: "..\..\LICENSE"; DestDir: "{app}"; DestName: "LICENSE"; Flags: ignoreversion

[Code]
var
  UninstallRan: Boolean;

procedure CurStepChanged(CurStep: TSetupStep);
var
  ResultCode: Integer;
begin
  if (CurStep = ssPostInstall) and WizardIsTaskSelected('service') then
  begin
    // Register the service, then start it now (StartType is automatic,
    // so -install alone would only take effect at the next boot).
    if Exec(ExpandConstant('{app}\ads-router.exe'), '-install', ExpandConstant('{app}'),
        SW_SHOWNORMAL, ewWaitUntilTerminated, ResultCode) and (ResultCode = 0) then
      Exec(ExpandConstant('{app}\ads-router.exe'), '-start', ExpandConstant('{app}'),
        SW_SHOWNORMAL, ewWaitUntilTerminated, ResultCode);
  end;
end;

procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
var
  ResultCode: Integer;
begin
  // Stop and remove the service before the files go away. If no service
  // was ever installed the flags exit non-zero — harmless here.
  if (CurUninstallStep = usUninstall) and not UninstallRan then
  begin
    UninstallRan := True;
    Exec(ExpandConstant('{app}\ads-router.exe'), '-stop', ExpandConstant('{app}'),
      SW_HIDE, ewWaitUntilTerminated, ResultCode);
    Exec(ExpandConstant('{app}\ads-router.exe'), '-uninstall', ExpandConstant('{app}'),
      SW_HIDE, ewWaitUntilTerminated, ResultCode);
  end;
end;