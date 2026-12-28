; Self IDE installer (NSIS). Built by scripts/windows-package.sh:
;   makensis -DVERSION=x.y.z -DSRCDIR=<dir with SelfIDE.exe> -DOUTFILE=<out> installer.nsi
Unicode true
!include "MUI2.nsh"
!include "LogicLib.nsh"

!ifndef VERSION
  !define VERSION "0.0.0"
!endif
!ifndef SRCDIR
  !define SRCDIR "..\..\dist-windows"
!endif
!ifndef OUTFILE
  !define OUTFILE "SelfIDE-Setup.exe"
!endif

Name "Self IDE"
OutFile "${OUTFILE}"
InstallDir "$LOCALAPPDATA\Programs\Self IDE"
InstallDirRegKey HKCU "Software\SelfIDE" "InstallDir"
RequestExecutionLevel user
SetCompressor /SOLID lzma

!define MUI_ICON "icon.ico"
!define MUI_UNICON "icon.ico"
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!define MUI_FINISHPAGE_RUN "$INSTDIR\SelfIDE.exe"
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"

Function EnsureWebView2
  ; The Evergreen runtime registers this key (machine 32-bit view or per-user).
  ReadRegStr $0 HKLM "SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}" "pv"
  ${If} $0 == ""
    ReadRegStr $0 HKCU "Software\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}" "pv"
  ${EndIf}
  ${If} $0 == ""
  ${OrIf} $0 == "0.0.0.0"
    DetailPrint "Installing the Microsoft WebView2 runtime..."
    NSISdl::download "https://go.microsoft.com/fwlink/p/?LinkId=2124703" "$TEMP\MicrosoftEdgeWebview2Setup.exe"
    Pop $1
    ${If} $1 == "success"
      ExecWait '"$TEMP\MicrosoftEdgeWebview2Setup.exe" /silent /install' $2
      Delete "$TEMP\MicrosoftEdgeWebview2Setup.exe"
    ${Else}
      MessageBox MB_ICONEXCLAMATION|MB_OK "Could not download the WebView2 runtime ($1). Install it from https://developer.microsoft.com/microsoft-edge/webview2/ and start Self IDE again."
    ${EndIf}
  ${EndIf}
FunctionEnd

Section "Install"
  SetOutPath "$INSTDIR"
  File "${SRCDIR}\SelfIDE.exe"
  File "icon.ico"
  WriteUninstaller "$INSTDIR\Uninstall.exe"
  Call EnsureWebView2
  CreateDirectory "$SMPROGRAMS\Self IDE"
  CreateShortcut "$SMPROGRAMS\Self IDE\Self IDE.lnk" "$INSTDIR\SelfIDE.exe" "" "$INSTDIR\icon.ico"
  CreateShortcut "$SMPROGRAMS\Self IDE\Uninstall Self IDE.lnk" "$INSTDIR\Uninstall.exe"
  WriteRegStr HKCU "Software\SelfIDE" "InstallDir" "$INSTDIR"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\SelfIDE" "DisplayName" "Self IDE"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\SelfIDE" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\SelfIDE" "DisplayIcon" "$INSTDIR\icon.ico"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\SelfIDE" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteRegDWORD HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\SelfIDE" "NoModify" 1
SectionEnd

Section "Uninstall"
  Delete "$INSTDIR\SelfIDE.exe"
  Delete "$INSTDIR\icon.ico"
  Delete "$INSTDIR\Uninstall.exe"
  RMDir "$INSTDIR"
  Delete "$SMPROGRAMS\Self IDE\Self IDE.lnk"
  Delete "$SMPROGRAMS\Self IDE\Uninstall Self IDE.lnk"
  RMDir "$SMPROGRAMS\Self IDE"
  DeleteRegKey HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\SelfIDE"
  DeleteRegKey HKCU "Software\SelfIDE"
SectionEnd
