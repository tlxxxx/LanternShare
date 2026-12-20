#include <flutter/dart_project.h>
#include <flutter/flutter_view_controller.h>
#include <windows.h>
#include <algorithm>

#include "flutter_window.h"
#include "utils.h"

int APIENTRY wWinMain(_In_ HINSTANCE instance, _In_opt_ HINSTANCE prev,
                      _In_ wchar_t *command_line, _In_ int show_command) {
  constexpr auto title = L"灯传 · Lantern Share";
  // A second launch restores the tray window instead of starting a second
  // transfer engine against the same user profile.
  if (!GetEnvironmentVariableW(L"LANTERN_PROFILE", nullptr, 0)) {
    HANDLE mutex = CreateMutexW(nullptr, FALSE, L"Local\\LanternShare.Desktop.v1");
    if (mutex && GetLastError() == ERROR_ALREADY_EXISTS) {
      HWND existing = nullptr;
      for (int retry=0; !existing && retry<18; ++retry) {
        existing = FindWindowW(L"FLUTTER_RUNNER_WIN32_WINDOW",title);
        if (!existing) Sleep(60);
      }
      if (existing) {
        ShowWindow(existing,SW_RESTORE);
        SetForegroundWindow(existing);
        CloseHandle(mutex);
        return EXIT_SUCCESS;
      }
    }
  }
  // Attach to console when present (e.g., 'flutter run') or create a
  // new console when running with a debugger.
  if (!::AttachConsole(ATTACH_PARENT_PROCESS) && ::IsDebuggerPresent()) {
    CreateAndAttachConsole();
  }

  // Initialize COM, so that it is available for use in the library and/or
  // plugins.
  ::CoInitializeEx(nullptr, COINIT_APARTMENTTHREADED);

  flutter::DartProject project(L"data");

  std::vector<std::string> command_line_arguments =
      GetCommandLineArguments();

  project.set_dart_entrypoint_arguments(std::move(command_line_arguments));

  FlutterWindow window(project);
  RECT area{};
  SystemParametersInfoW(SPI_GETWORKAREA,0,&area,0);
  int dpi=static_cast<int>(GetDpiForSystem());
  int width=MulDiv(area.right-area.left,96,dpi);
  int height=MulDiv(area.bottom-area.top,96,dpi);
  const int w=std::clamp(width-48,440,1120);
  const int h=std::clamp(height-48,480,780);
  Win32Window::Point origin(std::max(0,(width-w)/2),std::max(0,(height-h)/2));
  Win32Window::Size size(w,h);
  if (!window.Create(title, origin, size)) {
    return EXIT_FAILURE;
  }
  window.SetQuitOnClose(true);

  ::MSG msg;
  while (::GetMessage(&msg, nullptr, 0, 0) > 0) {
    ::TranslateMessage(&msg);
    ::DispatchMessage(&msg);
  }

  // A thread-level quit can bypass WM_CLOSE. Tear down the Flutter view and
  // its shell icon with a valid controller before releasing the COM apartment.
  if (window.GetHandle() && ::IsWindow(window.GetHandle())) {
    ::DestroyWindow(window.GetHandle());
  }
  ::CoUninitialize();
  return EXIT_SUCCESS;
}

