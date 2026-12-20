Unicode True
!include "MUI2.nsh"
!include "LogicLib.nsh"
!include "x64.nsh"

!define PRODUCT "灯传"
!define EXE "lantern_share.exe"
!define ARP "Software\Microsoft\Windows\CurrentVersion\Uninstall\LanternShare"
!define HOME "$LOCALAPPDATA\Programs\LanternShare"
!define MUI_ICON "${ICONFILE}"
!define MUI_UNICON "${ICONFILE}"
Name "灯传 · Lantern Share"
OutFile "${DESTFILE}"
InstallDir "${HOME}"
RequestExecutionLevel user
SetCompressor /SOLID lzma
SetCompressorDictSize 32
ShowInstDetails show
ShowUninstDetails show
BrandingText "Lantern Share  ${VERSION}"
VIProductVersion "${VERSION}.0"
VIAddVersionKey /LANG=2052 "ProductName" "灯传 · Lantern Share"
VIAddVersionKey /LANG=2052 "CompanyName" "Lantern Share"
VIAddVersionKey /LANG=2052 "FileDescription" "灯传 Windows 安装程序"
VIAddVersionKey /LANG=2052 "FileVersion" "${VERSION}.0"
VIAddVersionKey /LANG=2052 "LegalCopyright" "Copyright © 2026 Lantern Share"

!define MUI_ABORTWARNING
!define MUI_WELCOMEPAGE_TITLE "安装灯传 ${VERSION}"
!define MUI_WELCOMEPAGE_TEXT "在你的设备间直接传文件。安装程序会将灯传安装到当前 Windows 账户，并创建桌面与开始菜单快捷方式。$\r$\n$\r$\n安装前请先从任务栏托盘退出灯传。更新将保留本机身份、配对、授权和接收文件。"
!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_INSTFILES
!define MUI_FINISHPAGE_RUN "$INSTDIR\${EXE}"
!define MUI_FINISHPAGE_RUN_TEXT "启动灯传"
!insertmacro MUI_PAGE_FINISH
!define MUI_UNCONFIRMPAGE_TEXT_TOP "将移除灯传应用及其快捷方式。保留接收文件和本机配置，重新安装会恢复已有授权。若不希望保留，请先在应用内撤销共享并解除配对。"
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "SimpChinese"

!macro EnsureClosed
  FindWindow $0 "FLUTTER_RUNNER_WIN32_WINDOW" "灯传 · Lantern Share"
  ${If} $0 != 0
    MessageBox MB_ICONEXCLAMATION|MB_OK "灯传正在运行。请右键任务栏托盘中的灯传图标，选择“退出并停止共享”，然后重试。" /SD IDOK
    SetErrorLevel 2
    Abort
  ${EndIf}
!macroend

Function .onInit
  SetShellVarContext current
  ${IfNot} ${RunningX64}
    MessageBox MB_ICONSTOP|MB_OK "此版本需要 64 位 Windows。" /SD IDOK
    SetErrorLevel 3
    Abort
  ${EndIf}
  !insertmacro EnsureClosed
FunctionEnd

Function un.onInit
  SetShellVarContext current
  !insertmacro EnsureClosed
FunctionEnd

Section "灯传" SecMain
  SetOutPath "$INSTDIR"
  SetOverwrite on
  File /r "${STAGE}\*.*"
  WriteUninstaller "$INSTDIR\Uninstall.exe"
  ; Custom /D= paths are isolated extractions (no shell integration).
  ${If} $INSTDIR == "${HOME}"
    SetRegView 64
    CreateShortcut "$DESKTOP\灯传.lnk" "$INSTDIR\${EXE}"
    CreateShortcut "$SMPROGRAMS\灯传.lnk" "$INSTDIR\${EXE}"
    WriteRegStr HKCU "${ARP}" "DisplayName" "灯传 · Lantern Share"
    WriteRegStr HKCU "${ARP}" "DisplayVersion" "${VERSION}"
    WriteRegStr HKCU "${ARP}" "Publisher" "Lantern Share"
    WriteRegStr HKCU "${ARP}" "InstallLocation" "$INSTDIR"
    WriteRegStr HKCU "${ARP}" "DisplayIcon" "$INSTDIR\${EXE}"
    WriteRegStr HKCU "${ARP}" "UninstallString" '"$INSTDIR\Uninstall.exe"'
    WriteRegStr HKCU "${ARP}" "QuietUninstallString" '"$INSTDIR\Uninstall.exe" /S'
    WriteRegDWORD HKCU "${ARP}" "NoModify" 1
    WriteRegDWORD HKCU "${ARP}" "NoRepair" 1
    WriteRegDWORD HKCU "${ARP}" "EstimatedSize" ${SIZEKB}
  ${EndIf}
SectionEnd

Section "Uninstall"
  ${If} $INSTDIR == "${HOME}"
    SetRegView 64
    Delete "$DESKTOP\灯传.lnk"
    Delete "$SMPROGRAMS\灯传.lnk"
    DeleteRegKey HKCU "${ARP}"
  ${EndIf}
  ; Generated manifest contains only shipped files and empty directories.
  !include "${DELETE_MANIFEST}"
  Delete "$INSTDIR\Uninstall.exe"
  RMDir "$INSTDIR"
SectionEnd
