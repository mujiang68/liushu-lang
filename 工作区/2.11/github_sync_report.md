# 六书 2.11 GitHub 同步报告（2026-12-31）

## 一、每日 GitHub 反馈巡检

- 仓库：`mujiang68/liushu-lang`（分支 `main`）
- 巡检范围：Issues（OPEN / all）、Pull Requests（open / all）
- 结果：Issues `totalCount: 0`（OPEN 与 all 均空）；Pull Requests `[]`（open 与 all 均空）。
- 结论：**无新增反馈**（本轮无 Issue / PR / 评论待处理）。
- 本轮仍按既定计划完成六书 2.11 的本地实现、验证与 GitHub 文档/源码同步。

## 二、2.11 变更摘要

主题：**跨平台原生编译（Windows 11 `.exe` 优先）**，把 `--原生编译` 从只能产 Linux ELF 升级为同一份纯中文源码可指定六种原生目标。

### 引擎（`六书完美移植/引擎/六书2/`）

| 文件 | 变更 |
|---|---|
| `version.go` | `LangMinor=11`、`LangVersion="2.11"`、`EngineVersion="2.11.0"`；`--版本` 输出 `六书 2.11 ｜ 引擎 2.11.0 ｜ 比特格式 1` |
| `native_target.go`（新） | 六目标 `linux-x64`、`linux-arm64`、`windows-x64`、`windows-arm64`、`darwin-x64`、`darwin-arm64`；Windows 默认 `.exe`；常用别名；host 默认目标；`debug/buildinfo` + `debug/pe`/`elf`/`macho` 产物格式/架构二次校验 |
| `platform.go`（新） | 注册 `系统名称()`（Windows/Linux/macOS）与 `处理器架构()`（x64/ARM64/x86），解释器与原生共用 |
| `native.go` | 解析 `--原生编译 [--目标 目标] 程序.ls [输出]`；`--目标`/`-目标`/`--目标=` 可在输入前后；Windows 目标默认输出 `<程序名>.exe`；成功提示 `原生编译成功（<目标>）：<路径>`；`nativeKeep` 增加 `platform.go`、`console_other.go`、`console_windows.go`；构建 env 加 `CGO_ENABLED=0`、`GOOS`、`GOARCH`；编译后调用 `verifyNativeBinary`；调试坏代码路径改为 `filepath.Join(os.TempDir(), "liushu_native_broken.go")`；更新用法文案 |
| `main.go` | `--帮助` 用法行 `六书 --原生编译 [--目标 目标] 程序.ls [输出]`，新增 2.11 跨平台说明 |
| `native_target_test.go`（新） | `TestResolveNativeTargets`、`TestParseNativeCompileArgs` |

### 新增测试 / 脚本 / 文档

- `六书文档/六书2.11_跨平台原生测试.ls`：5 节（平台信息、版本、核心标准库/摘要/路径、64 线程原子+互斥锁、异常）；末尾输出 `2.11 跨平台原生测试通过`。
- `工作区/2.11/run_matrix211.sh`：全量回归 + 2.11 解释器/原生逐字节对比 + 六目标编译与 `file` 校验 + Windows `.exe` 默认名 + 非法/缺失目标中文报错 + Windows 引擎 x64/arm64 交叉构建 + `go test -race` 6 项 + `go vet`。
- `六书文档/六书2.11_跨平台原生手册.md`、`六书文档/六书2.11_进展报告.md`、`六书完美移植/验收/六书2.11_验证日志.txt`。
- 更新文档：根 `README.md`、`六书文档/README.md`、`六书文档/内置函数速查.md`、`六书文档/六书文档总索引.md`、`六书文档/原生编译指南.md`、`六书文档/语言特性对照表.md`。

## 三、GitHub 推送记录（`main`）

| 序号 | commit | 内容 |
|---|---|---|
| 1 | `e553be02d629a53757481599e1dc27f7824b8974` | `version.go`、`platform.go`、`native_target.go`、`native_target_test.go` |
| 2 | `9232101eaf69acd37d0bbd47a873833467c58e34` | `main.go` |
| 3 | `db9214fe060d2b8001e96a440251b1a2fcefe335` | `native.go` |
| 4 | `b716a01a443579704f6df27467848cb38a847f85` | `六书2.11_跨平台原生测试.ls`、`工作区/2.11/run_matrix211.sh` |
| 5 | `38e0574c03e9b207b83699b3700fbc0547aab7a0` | `六书2.11_跨平台原生手册.md` |
| 6 | `d6b0cb1d3cc2950af7054b386efe85ef24f4f316` | `六书2.11_进展报告.md`、`六书2.11_验证日志.txt` |
| 7 | `3e909a22113655242bebe2c0788bb3e1d22290d9` | `内置函数速查.md`、`六书文档总索引.md`、`原生编译指南.md` |
| 8 | `ae69fd6c859699b3ba48bfcd0561e657a61c5489` | 根 `README.md`（2.11，版本历史 2.10 → 2.11） |
| 9 | `c729182081cd0f082ca17b888ee678b2b34e3a80` | `六书文档/README.md`（2.11，相对路径链接） |
| 10 | `5cfc77019471a12856111ca05a13fcdcf04e26c0` | `六书文档/语言特性对照表.md`（2.11 跨平台行与路线图） |

### 远端 blob 核对（本地 Git blob sha 与 GitHub 返回一致）

| 文件 | 远端 blob sha | 大小 |
|---|---|---:|
| `README.md` | `7089f47b97d43e3e2cc2d663350bc80e81001988` | 24901 |
| `六书文档/README.md` | `6428c55a9f6c203ee37bcdb80a6024dc08351c85` | 23873 |
| `六书文档/语言特性对照表.md` | `d09cb6d7eec11153569d8be53163d4e0cdc74ac4` | 34122 |
| `六书文档/内置函数速查.md` | `a0a5a4725330cbb18dd236ddaf96a838110a6501` | 6958 |
| `六书文档/六书文档总索引.md` | `8a6d3ed69c2f3b4be787b249e06472bd183dfc69` | 10404 |
| `六书文档/原生编译指南.md` | `85800567d8a98b70bd72c4f7e23f2f7e7e5897b7` | 13257 |
| `六书文档/六书2.11_跨平台原生手册.md` | `c0e474bcca170553656f1046410d1d43e3fee28e` | 7900 |
| `六书文档/六书2.11_进展报告.md` | `868e5ab20cb43831396376bec08300d12570b823` | 4847 |
| `六书文档/六书2.11_跨平台原生测试.ls` | `f67df05a859041e2dbcf8cf5499b26d5435814eb` | 1534 |
| `六书完美移植/验收/六书2.11_验证日志.txt` | `3d1dbb4ce9ebeeab8a08fb1e1465f8004f82721d` | 5419 |
| `工作区/2.11/run_matrix211.sh` | `8e1798ce11415cd0655ac7664c5f9e8f8b138ba7` | 5790 |
| `六书完美移植/引擎/六书2/version.go` | `ce492bf1ce65a61151148c3cb897fa7b33f292ce` | 3474 |
| `六书完美移植/引擎/六书2/platform.go` | `ff7013514819cf65285b315f39f77b4189afbdde` | 1020 |
| `六书完美移植/引擎/六书2/native_target.go` | `fa0de32376a2d955450dc9bbd5bae31d67c2b217` | 5203 |
| `六书完美移植/引擎/六书2/native_target_test.go` | `baeef03ebdfae5f8cc3d432916ea93cce1651f8f` | 2191 |
| `六书完美移植/引擎/六书2/native.go` | `ab42ab3b6abac01d86b545ca0e3c971b2499a469` | 20163 |
| `六书完美移植/引擎/六书2/main.go` | `e21917e4951dc9bcad65405428013c04b90d2fc1` | 14061 |

说明：仅推送 2.11 功能性改动文件与相关文档/脚本；未推送本机纯格式化差异文件、任何编译二进制、旧 zip、图片或凭据。远端原有 `六书完美移植/引擎/六书2/字库说明.md` 保留不动。

## 四、验证摘要（本地开发环境 Linux x86-64 2 vCPU）

- 全量矩阵 `bash 工作区/2.11/run_matrix211.sh` → `ALL_PASS_211`。
- 2.1–2.10 全量回归 → `ALL_PASS_210`。
- 2.11 `--测试 六书文档/六书2.11_跨平台原生测试.ls`：通过 1 失败 0。
- 2.11 测试解释器输出与 Linux x64 原生产物逐字节一致。
- 六目标产物 `file` 校验全部通过，大小：
  - `linux-x64`：4,497,684 B（ELF 64-bit LSB executable, x86-64）
  - `linux-arm64`：4,402,047 B（ELF 64-bit LSB executable, ARM aarch64）
  - `windows-x64`：4,636,160 B（PE32+ executable x86-64，含 Go 构建信息 `GOOS=windows GOARCH=amd64`）
  - `windows-arm64`：4,407,808 B（PE32+ executable Aarch64）
  - `darwin-x64`：4,433,120 B（Mach-O 64-bit x86_64）
  - `darwin-arm64`：4,310,594 B（Mach-O 64-bit arm64）
- Windows 默认扩展名 `.exe`、非法目标/缺失目标退出码 2 中文报错通过。
- Windows 版引擎交叉构建通过：`六书_windows_x64.exe`（PE32+ x86-64，约 13 MB）、`六书_windows_arm64.exe`（PE32+ Aarch64，约 13 MB）；Linux 引擎 `bin/六书_linux` 已重建。
- `go test -race` 6 项通过；`go vet` 干净。

## 五、诚实边界与未完成项

- 开发环境为 Linux，无真实 Windows 11 实机/Wine，**未在 Windows 11 上实际运行 `.exe` 验收**；已通过 PE 头、架构、Go 构建信息、文件格式校验，Windows 控制台/路径等将在真实 Windows 11 环境复测。
- 当前测试机仅 2 vCPU，未做 16/128/1024 逻辑核真机吞吐实测（2.10 已说明）。
- 用户提出的“底层语言”完整目标（固定宽度整数、指针/地址、结构体、手动内存、Win32 FFI、自研/机器码后端、GUI）尚未实现，规划在 2.12 及后续阶段。
- 仅在开发环境执行，未触碰 X99；X99 `G:\_MarvisMemory` 待上线后同步。
- 源码包 `六书文档/六书2.11_源码_20261231.zip`（约 0.57 MB，209 项）仅本地交付，不入 GitHub 仓库（仓库不含 zip/二进制）。
