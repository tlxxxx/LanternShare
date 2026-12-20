#include "flutter_window.h"
#include <flutter/standard_method_codec.h>
#include <shobjidl.h>
#include <shellapi.h>
#include <commctrl.h>
#include <optional>
#include <vector>
#include "resource.h"
#include "flutter/generated_plugin_registrant.h"

using Value=flutter::EncodableValue;
using List=flutter::EncodableList;
static constexpr UINT kTray=WM_APP+81;
static constexpr UINT kFiles=WM_APP+82;
static std::string Utf8(const wchar_t* input) {
  int n=WideCharToMultiByte(CP_UTF8,0,input,-1,nullptr,0,nullptr,nullptr);
  if(n<1) return {};
  std::string out(n,'\0');
  WideCharToMultiByte(CP_UTF8,0,input,-1,out.data(),n,nullptr,nullptr);
  out.resize(n-1);
  return out;
}
static std::wstring Wide(const std::string& input) {
  int n=MultiByteToWideChar(CP_UTF8,0,input.c_str(),-1,nullptr,0);
  if(n<1) return {};
  std::wstring out(n,L'\0');
  MultiByteToWideChar(CP_UTF8,0,input.c_str(),-1,out.data(),n);
  out.resize(n-1);
  return out;
}
static List Choose(HWND hwnd,bool dir) {
  List files;
  IFileOpenDialog* dlg=nullptr;
  if(FAILED(CoCreateInstance(CLSID_FileOpenDialog,nullptr,CLSCTX_INPROC_SERVER,IID_PPV_ARGS(&dlg)))) return files;
  DWORD options=0;
  dlg->GetOptions(&options);
  dlg->SetOptions(options | FOS_FORCEFILESYSTEM | FOS_DONTADDTORECENT | FOS_NODEREFERENCELINKS |
    (dir?FOS_PICKFOLDERS:(FOS_ALLOWMULTISELECT|FOS_FILEMUSTEXIST)));
  dlg->SetTitle(dir?L"选择文件夹":L"选择要发送的文件");
  IShellItemArray* items=nullptr;
  if(SUCCEEDED(dlg->Show(hwnd))&&SUCCEEDED(dlg->GetResults(&items))){
    DWORD count=0;items->GetCount(&count);
    for(DWORD i=0;i<count;i++){
      IShellItem* item=nullptr;
      if(SUCCEEDED(items->GetItemAt(i,&item))){
        PWSTR path=nullptr;
        if(SUCCEEDED(item->GetDisplayName(SIGDN_FILESYSPATH,&path))){
          files.emplace_back(Utf8(path));CoTaskMemFree(path);
        }
        item->Release();
      }
    }
    items->Release();
  }
  dlg->Release();
  return files;
}
static LRESULT CALLBACK DropChild(HWND h,UINT m,WPARAM w,LPARAM l,UINT_PTR id,DWORD_PTR owner){
  if(m==WM_DROPFILES)return SendMessage(reinterpret_cast<HWND>(owner),kFiles,w,0);
  if(m==WM_NCDESTROY)RemoveWindowSubclass(h,DropChild,id);
  return DefSubclassProc(h,m,w,l);
}
FlutterWindow::FlutterWindow(const flutter::DartProject& project):project_(project){}
FlutterWindow::~FlutterWindow(){}
bool FlutterWindow::OnCreate(){
  if(!Win32Window::OnCreate())return false;
  RECT frame=GetClientArea();
  flutter_controller_=std::make_unique<flutter::FlutterViewController>(
    frame.right-frame.left,frame.bottom-frame.top,project_);
  if(!flutter_controller_->engine()||!flutter_controller_->view())return false;
  RegisterPlugins(flutter_controller_->engine());
  HWND child=flutter_controller_->view()->GetNativeWindow();
  SetChildContent(child);
  HWND window=GetHandle();
  DragAcceptFiles(child,TRUE);
  DragAcceptFiles(window,TRUE);
  SetWindowSubclass(child,DropChild,1,reinterpret_cast<DWORD_PTR>(window));
  tray_.cbSize=sizeof(tray_);tray_.hWnd=window;tray_.uID=1;
  tray_.uCallbackMessage=kTray;tray_.uFlags=NIF_ICON|NIF_MESSAGE|NIF_TIP;
  tray_.hIcon=LoadIcon(GetModuleHandle(nullptr),MAKEINTRESOURCE(IDI_APP_ICON));
  wcscpy_s(tray_.szTip,L"灯传 · 双击打开");
  installed_=Shell_NotifyIcon(NIM_ADD,&tray_)!=FALSE;
  channel_=std::make_unique<flutter::MethodChannel<Value>>(
    flutter_controller_->engine()->messenger(),"lantern/native",&flutter::StandardMethodCodec::GetInstance());
  channel_->SetMethodCallHandler([this,window](const auto& call,auto result){
    const auto& method=call.method_name();
    if(method=="folder"||method=="files"||method=="scan"){
      result->Success(Value(Choose(window,method=="folder")));return;
    }
    if(method=="tray"){
      const auto* on=std::get_if<bool>(call.arguments());
      minimize_=on&&*on;
    }else if(method=="alert"&&!IsWindowVisible(window)&&installed_){
      tray_.uFlags=NIF_INFO;tray_.dwInfoFlags=NIIF_INFO;
      wcscpy_s(tray_.szInfoTitle,L"灯传");
      wcscpy_s(tray_.szInfo,L"有新的连接或文件请求，点击查看");
      Shell_NotifyIcon(NIM_MODIFY,&tray_);
      tray_.uFlags=NIF_ICON|NIF_MESSAGE|NIF_TIP;
    }else if(method=="openDownloads"){
      const auto* path=std::get_if<std::string>(call.arguments());
      if(path&&!path->empty()){
        auto wide=Wide(*path);
        if(GetFileAttributesW(wide.c_str())!=INVALID_FILE_ATTRIBUTES){
          if((GetFileAttributesW(wide.c_str())&FILE_ATTRIBUTE_DIRECTORY)==0){
            auto p=wide.find_last_of(L"\\/");
            if(p!=std::wstring::npos)wide.resize(p);
          }
          if(GetFileAttributesW(wide.c_str())&FILE_ATTRIBUTE_DIRECTORY)
            ShellExecuteW(window,L"open",wide.c_str(),nullptr,nullptr,SW_SHOWNORMAL);
        }
      }
    }
    result->Success();
  });
  flutter_controller_->engine()->SetNextFrameCallback([&](){this->Show();});
  flutter_controller_->ForceRedraw();
  return true;
}
void FlutterWindow::OnDestroy(){
  if(installed_){Shell_NotifyIcon(NIM_DELETE,&tray_);installed_=false;}
  channel_.reset();
  flutter_controller_.reset();
  Win32Window::OnDestroy();
}
LRESULT FlutterWindow::MessageHandler(HWND hwnd,UINT const message,
 WPARAM const wparam,LPARAM const lparam) noexcept {
  static const UINT recreate=RegisterWindowMessage(L"TaskbarCreated");
  if(message==recreate&&tray_.hWnd){installed_=Shell_NotifyIcon(NIM_ADD,&tray_)!=FALSE;return 0;}
  auto reveal=[hwnd](){ShowWindow(hwnd,SW_RESTORE);SetForegroundWindow(hwnd);};
  if(message==WM_COMMAND && lparam==0){
    if(LOWORD(wparam)==IDM_LANTERN_OPEN){reveal();return 0;}
    if(LOWORD(wparam)==IDM_LANTERN_EXIT){
      minimize_=false;
      PostMessage(hwnd,WM_CLOSE,0,0);
      return 0;
    }
  }
  if(message==kTray){
    if(lparam==WM_LBUTTONDBLCLK||lparam==NIN_BALLOONUSERCLICK){reveal();}
    else if(lparam==WM_RBUTTONUP){
      POINT p;GetCursorPos(&p);auto menu=CreatePopupMenu();
      AppendMenuW(menu,MF_STRING,IDM_LANTERN_OPEN,L"打开灯传");AppendMenuW(menu,MF_STRING,IDM_LANTERN_EXIT,L"退出并停止共享");
      SetForegroundWindow(hwnd);
      TrackPopupMenu(menu,TPM_RIGHTBUTTON,p.x,p.y,0,hwnd,nullptr);
      PostMessage(hwnd,WM_NULL,0,0);
      DestroyMenu(menu);
    }
    return 0;
  }
  if(message==WM_CLOSE&&installed_&&minimize_){ShowWindow(hwnd,SW_HIDE);return 0;}
  if(message==kFiles||message==WM_DROPFILES){
    auto drop=reinterpret_cast<HDROP>(wparam);List list;
    auto n=DragQueryFileW(drop,0xFFFFFFFF,nullptr,0);
    for(UINT i=0;i<n;i++){
      auto len=DragQueryFileW(drop,i,nullptr,0)+1;
      std::vector<wchar_t> p(len);DragQueryFileW(drop,i,p.data(),len);
      list.emplace_back(Utf8(p.data()));
    }
    DragFinish(drop);
    if(channel_)channel_->InvokeMethod("drop",std::make_unique<Value>(list));
    return 0;
  }
  if(message==WM_GETMINMAXINFO){
    auto info=reinterpret_cast<MINMAXINFO*>(lparam);
    info->ptMinTrackSize.x=440;info->ptMinTrackSize.y=560;return 0;
  }
  if(flutter_controller_){
    std::optional<LRESULT> r=flutter_controller_->HandleTopLevelWindowProc(hwnd,message,wparam,lparam);
    if(r)return *r;
    if(message==WM_FONTCHANGE)flutter_controller_->engine()->ReloadSystemFonts();
  }
  return Win32Window::MessageHandler(hwnd,message,wparam,lparam);
}
