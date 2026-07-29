#ifndef MyAppVersion
#define MyAppVersion "1.1.0"
#endif

#define MyAppName "Forcey"
#define MyAppPublisher "okix"
#define MyAppURL "https://github.com/okixk/forcey"
#define MyAppExeName "forcey.exe"

[Setup]
AppId={{8C4767B6-E154-4BBC-B43A-86613CB8525D}
AppName={#MyAppName}
AppVersion={#MyAppVersion}
AppPublisher={#MyAppPublisher}
AppPublisherURL={#MyAppURL}
AppSupportURL={#MyAppURL}/issues
AppUpdatesURL={#MyAppURL}/releases
DefaultDirName={localappdata}\Programs\Forcey
DefaultGroupName=Forcey
DisableProgramGroupPage=yes
PrivilegesRequired=lowest
OutputDir=..\dist
OutputBaseFilename=forcey-setup-x64
SetupIconFile=..\assets\forcey.ico
UninstallDisplayIcon={app}\forcey.ico
Compression=lzma2/ultra64
SolidCompression=yes
WizardStyle=modern
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
ChangesAssociations=yes
ChangesEnvironment=yes
CloseApplications=no
RestartApplications=no
LicenseFile=..\LICENSE

[Files]
Source: "..\dist\release\forcey.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\dist\release\forcey-gui.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\dist\release\forcey.ico"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\dist\release\README.md"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\dist\release\LICENSE"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\dist\release\THIRD_PARTY.md"; DestDir: "{app}"; Flags: ignoreversion

[Registry]
Root: HKCU; Subkey: "Software\Classes\AllFilesystemObjects\shell\forcey"; ValueType: string; ValueName: "MUIVerb"; ValueData: "Forcey"; Flags: uninsdeletekey
Root: HKCU; Subkey: "Software\Classes\AllFilesystemObjects\shell\forcey"; ValueType: string; ValueName: "Icon"; ValueData: "{app}\forcey.ico"
Root: HKCU; Subkey: "Software\Classes\AllFilesystemObjects\shell\forcey"; ValueType: string; ValueName: "Position"; ValueData: "Bottom"
Root: HKCU; Subkey: "Software\Classes\AllFilesystemObjects\shell\forcey"; ValueType: string; ValueName: "MultiSelectModel"; ValueData: "Player"
Root: HKCU; Subkey: "Software\Classes\AllFilesystemObjects\shell\forcey\command"; ValueType: string; ValueName: ""; ValueData: """{app}\forcey-gui.exe"" ""%1"""

[Code]
function NormalizedPath(Value: string): string;
begin
  Value := Trim(Value);
  if (Length(Value) >= 2) and (Value[1] = '"') and (Value[Length(Value)] = '"') then
    Value := Copy(Value, 2, Length(Value) - 2);
  while (Length(Value) > 3) and (Value[Length(Value)] = '\') do
    Delete(Value, Length(Value), 1);
  Result := Lowercase(Value);
end;

function PathContains(PathValue, Entry: string): Boolean;
var
  Remaining: string;
  Part: string;
  Separator: Integer;
begin
  Result := False;
  Remaining := PathValue;
  while Remaining <> '' do
  begin
    Separator := Pos(';', Remaining);
    if Separator = 0 then
    begin
      Part := Remaining;
      Remaining := '';
    end
    else
    begin
      Part := Copy(Remaining, 1, Separator - 1);
      Delete(Remaining, 1, Separator);
    end;
    if NormalizedPath(Part) = NormalizedPath(Entry) then
    begin
      Result := True;
      Exit;
    end;
  end;
end;

procedure AddInstallPath();
var
  CurrentPath: string;
  InstallPath: string;
begin
  InstallPath := ExpandConstant('{app}');
  if not RegQueryStringValue(HKCU, 'Environment', 'Path', CurrentPath) then
    CurrentPath := '';
  if PathContains(CurrentPath, InstallPath) then
    Exit;
  if (CurrentPath <> '') and (CurrentPath[Length(CurrentPath)] <> ';') then
    CurrentPath := CurrentPath + ';';
  RegWriteExpandStringValue(HKCU, 'Environment', 'Path', CurrentPath + InstallPath);
end;

procedure RemoveInstallPath();
var
  CurrentPath: string;
  InstallPath: string;
  Remaining: string;
  Part: string;
  UpdatedPath: string;
  Separator: Integer;
begin
  InstallPath := ExpandConstant('{app}');
  if not RegQueryStringValue(HKCU, 'Environment', 'Path', CurrentPath) then
    Exit;

  Remaining := CurrentPath;
  UpdatedPath := '';
  while Remaining <> '' do
  begin
    Separator := Pos(';', Remaining);
    if Separator = 0 then
    begin
      Part := Remaining;
      Remaining := '';
    end
    else
    begin
      Part := Copy(Remaining, 1, Separator - 1);
      Delete(Remaining, 1, Separator);
    end;

    if (Trim(Part) <> '') and (NormalizedPath(Part) <> NormalizedPath(InstallPath)) then
    begin
      if UpdatedPath <> '' then
        UpdatedPath := UpdatedPath + ';';
      UpdatedPath := UpdatedPath + Part;
    end;
  end;
  RegWriteExpandStringValue(HKCU, 'Environment', 'Path', UpdatedPath);
end;

procedure CurStepChanged(CurStep: TSetupStep);
begin
  if CurStep = ssInstall then
  begin
    RegDeleteKeyIncludingSubkeys(HKCU, 'Software\Classes\*\shell\forcey');
    RegDeleteKeyIncludingSubkeys(HKCU, 'Software\Classes\Directory\shell\forcey');
  end;
  if CurStep = ssPostInstall then
    AddInstallPath();
end;

procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
begin
  if CurUninstallStep = usUninstall then
    RemoveInstallPath();
end;
