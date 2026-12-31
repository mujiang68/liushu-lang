# 六书 2.14（引擎 2.14.0）

纯中文编程语言六书的 2.14 版本，继续补底层系统编程与 Windows 互操作能力。

## 新增内置函数（8 个）

| 类别 | 内置函数 | 说明 |
|---|---|---|
| 字节序交换 | `字节交换16`、`字节交换32`、`字节交换64` | 协议打包、二进制读写时交换字节序 |
| 浮点位重解释 | `浮点位32`、`位转浮点32`、`浮点位64`、`位转浮点64` | IEEE-754 位模式与整数互转 |
| 通用 Win32 动态调用 | `Win32调用(库名, 函数名, 参数列表)` | 可调用任意 DLL 导出函数，支持数字/布尔/UTF-16 文字参数 |

## 验证

- `ALL_PASS_214`：2.1–2.13 全量回归 + 2.14 解释器/原生逐字节一致 + 六目标 PE/ELF/Mach-O + Windows 引擎 x64/ARM64 交叉构建 + `go test -race` 6 项 + `go vet`。
- Windows 11 x64 实机（QWQ）：2.14 引擎、`--测试`、2.14 原生 `.exe`、`示例_你好` 全部运行通过；`Win32调用` 实测 `GetCurrentProcessId`、`GetTickCount64`、`GetSystemMetrics(0/1)` 返回正常。
- 边界：Windows ARM64 未实机（仅交叉编译校验）；Win32 消息框 GUI 未点击；通用 FFI 目前仅 Windows DLL。

## 下载

- `liushu-2.14.0-windows-x64-arm64.zip`：Windows 11 x64/ARM64 引擎、原生示例 .exe、源码与使用说明。
- `liushu-2.14.0-source.zip`：引擎源码、文档、测试、验收日志与回归脚本。
- `liushu-linux-x64` / `liushu-linux-arm64`：Linux 引擎二进制（由 GitHub Actions 从源码构建）。
