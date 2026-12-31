# 六书 2.11（2.11.0）

> 历史发行补档 · 源码快照

## 版本亮点

- 跨平台原生编译：`--原生编译` 支持 `--目标` 六目标——Windows x64/ARM64（PE32+ `.exe`）、Linux x64/ARM64（ELF）、macOS x64/ARM64（Mach-O）。
- 新增 `verifyNativeBinary` 对产物文件头与 GOOS/GOARCH 构建信息二次校验，未知目标给中文提示。
- 新增平台内置函数：`系统名称()`、`处理器架构()`。
- Windows 版引擎 `六书_windows_x64.exe` / `六书_windows_arm64.exe` 交叉构建通过；`ALL_PASS_211`。

## 下载资产

- `liushu-2.11.0-source.zip`：引擎源码、文档、跨平台手册、测试与验收日志。

## 归档说明

- 当时没有 Windows 11 实机，Windows `.exe` 只完成 PE32+ 格式/架构/构建信息校验；首次 Windows 11 实机验收见 2.14。
- 标签指向六书 2.11 完成时的仓库提交；本页为旧版本补档，一般使用请优先下载最新版 v2.14.0。
