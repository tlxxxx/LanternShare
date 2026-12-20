# 灯传 · LanternShare

Windows x64 与 Android 间的文件直传应用。默认使用局域网，文件夹共享需要指定设备和目录。安装、配对及续传步骤见 [使用指南](docs/使用指南.md)，验证范围见 [测试报告](docs/测试报告.md)。

## 下载

[查看 v0.1.1 发布页](https://github.com/tlxxxx/LanternShare/releases/tag/v0.1.1)。Windows x64 可选安装版或免安装版；Android 下载 APK。发布页同时提供源码压缩包和 SHA-256 校验清单。

## 从源码构建

在 Windows 上使用 PowerShell 7、Flutter、Go（版本见 `engine/go.mod`）、Visual Studio C++ 桌面工具和 NSIS 3。Android 构建还需要 JDK 17、Android SDK 36 和 NDK 26.3.11579264。将 Flutter 与 Go 加入 PATH，设置 `JAVA_HOME` 和 `ANDROID_HOME`。

在项目根目录运行 `./scripts/build.ps1 -Target all`。默认产物进入 `dist/<版本号>`，可用 `-Output` 指定一个新的空目录。仅构建 Windows 时使用 `-Target windows`。依赖已缓存时可加 `-Offline`。仅打包源码时使用 `./scripts/package.ps1 -Target source`。

Android 签名由 `scripts/signing.ps1` 在构建机上处理。首次使用且未提供签名环境时，脚本会在项目外生成本机预览签名。其他机器生成的新签名无法直接覆盖原签名安装的版本。不要把密钥或密码加入源码。

## 测试

在根目录运行 `flutter analyze` 和 `flutter test`。在 `engine` 目录运行 `go test -count=1 -timeout 180s .`。常规引擎测试使用临时设备和测试文件，默认会启用局域网发现。公网、托管服务和超过 4 GiB 的测试均需单独启用。

Windows 安装验证可运行 `./scripts/windows-smoke.ps1 -Output <打包目录>`。请预先退出灯传。该脚本在隔离目录中验证安装、覆盖、托盘、免安装启动与卸载。
