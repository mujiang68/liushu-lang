# 六书语言 2.6 引擎缺失 5 文件 GitHub 补推报告

- 仓库：`mujiang68/liushu-lang`（公开，https://github.com/mujiang68/liushu-lang ）
- 分支：`main`
- 远端目录前缀：`六书完美移植/引擎/六书2/`
- 本地源目录：`/home/user/Doubao/chats/38462235180429826/六书完美移植/引擎/六书2/`
- 完成时间：2026-12-29（UTC+8）
- 提交者身份：`mujiang68 <borui69@qq.com>`（由 GitHub OAuth MCP 连接器按既有身份提交）

## 一、结论

5 个缺失文件全部补推成功，远端 blob sha1 与本地 `git hash-object` 结果**逐文件一致**，字节数一致，未发生截断或转写损坏。本次无阻塞项。

| # | 文件 | 本地字节 | 本地 / 远端 blob sha1 | 字节数 | 校验 | 远端提交 commit sha |
|---|------|---------|------------------------|-------|------|---------------------|
| 1 | `ext.go` | 12198 | `605776842c18547112ba5d531f33574fbdc7dd49` | 12198 | ✅ 一致 | `8849571a40dbe591a37ff425c5f5c47138afd7a7` |
| 2 | `gfx3d_builtins.go` | 6444 | `b906e3ead81792ce9944dba86f086ba2e274d1b1` | 6444 | ✅ 一致 | `69e74831821e53b20bb4b11cd7c6a6ab99dd6681` |
| 3 | `gfx_windows.go` | 24170 | `bdcde4a4d63e3ab9ac8d40593ee60dfb67e2d2bd` | 24170 | ✅ 一致 | `3b668f3a0b219333a95ebbfadbb81f435b3a243e` |
| 4 | `gl_egl_linux.go` | 35808 | `7976fcaf1aae206449d564b58b9b5f07940a6bf2` | 35808 | ✅ 一致 | `80825024926853331bd08aa9379af464ec589ff3` |
| 5 | `mc_assets.go` | 24631 | `a37f5351492c57d873a4b0a97dadf3c711392d67` | 24631 | ✅ 一致 | `03e005b03fa8493dab6c64ab7ad6a5fb60958f38` |

## 二、凭据排查与所选通道

### 2.1 本地 git/gh 直连排查（只检查是否存在，未打印令牌明文）

- `gh auth status`：未登录。
- 环境变量 `GITHUB_TOKEN` / `GH_TOKEN`：存在但长度为 0（空），不可用。
- `~/.config/gh`：不存在。
- `~/.git-credentials`：不存在；无 netrc；无配置 credential helper。
- 用空 token 调 `https://api.github.com/user`：返回 401 Bad credentials。

**结论：VM 内没有可用的本地 git/gh 凭据**，无法走 `git clone/push` 或 `gh api` 直连。GitHub OAuth 令牌由云端 MCP 连接器持有，VM 不可达，也未在任何提示词、日志、仓库文件中写入或泄露凭据。

### 2.2 实际使用方法

- 通道：已绑定的 github-remote MCP（connector 插件 id `354470401538`），`get_me` 核实登录身份为 `mujiang68`（id `233301866`）。
- 工具：`mcp__github_oauth__create_or_update_file`，**逐文件单独调用**，一次一个文件。
- 远端在推送前均不存在，故创建时不带 `sha`（更新已存在文件才需先 `get_file_contents` 取 blob sha）。
- `content` 参数传**纯文本**，由服务端自行做 base64；本侧未做二次 base64 编码。
- JSON 转义要点（本会话实测）：Go/C 源码字面量中的反斜杠换行 `\n` 在参数 JSON 中写成 `\\n`；缩进 tab 写成 `\t`；双引号写成 `\"`；反引号无需转义。
- 未使用强制推送（force push）；未触碰仓库其他文件；未推送二进制、截图、字库、编译产物或凭据。

## 三、逐文件核验记录

核验方法：
1. 本地 `git hash-object <file>` 得 blob sha1，并 `stat -c%s` 得字节数。
2. 推送后 `get_file_contents(owner, repo, path, ref:"main")` 取回远端文件，比对返回的 `content.sha`（blob sha1）与 `size`。
3. 两者 sha1 与字节数全部相同方记为成功；不一致即视为失败（本次无此类情况）。

### 1. ext.go（12198 B）
- 本地 sha1：`605776842c18547112ba5d531f33574fbdc7dd49`
- 远端 sha1：`605776842c18547112ba5d531f33574fbdc7dd49`，size 12198 ✅
- 提交：`8849571a40dbe591a37ff425c5f5c47138afd7a7`
- 备注：末尾换行；源码中 3 个反斜杠全部为 `\n`。

### 2. gfx3d_builtins.go（6444 B）
- 本地 sha1：`b906e3ead81792ce9944dba86f086ba2e274d1b1`
- 远端 sha1：`b906e3ead81792ce9944dba86f086ba2e274d1b1`，size 6444 ✅
- 提交：`69e74831821e53b20bb4b11cd7c6a6ab99dd6681`
- 备注：末尾无换行（末字节 `}`）；无反斜杠、无反引号。

### 3. gfx_windows.go（24170 B）
- 本地 sha1：`bdcde4a4d63e3ab9ac8d40593ee60dfb67e2d2bd`
- 远端 sha1：`bdcde4a4d63e3ab9ac8d40593ee60dfb67e2d2bd`，size 24170 ✅
- 提交：`3b668f3a0b219333a95ebbfadbb81f435b3a243e`
- 备注：末尾换行；文件首行 `//go:build windows`；2 个反斜杠均为转义引号 `\"标题\"`。

### 4. gl_egl_linux.go（35808 B）
- 本地 sha1：`7976fcaf1aae206449d564b58b9b5f07940a6bf2`
- 远端 sha1：`7976fcaf1aae206449d564b58b9b5f07940a6bf2`，size 35808 ✅
- 提交：`80825024926853331bd08aa9379af464ec589ff3`
- 备注：末尾换行；949 行 / 948 个换行，CR=0；110 个反斜杠全部为 `\n`（无 `\"`/`\t`/`\x` 等其他转义）。C 块（`/* ... */`，第 5–782 行）4 空格缩进，Go 块（第 783 行 `import "C"` 起）tab 缩进；首行 `//go:build linux && cgo`。
- 历史背景：上一轮（part_03）内联推送时该类含大量 Go/C 字符串字面量的文件在参数转写环节被截断（报 `invalid character '}' after array element` 等），未产生远端提交；本轮逐文件单传并按 `\\n` 转义后成功，sha1 字节级一致。

### 5. mc_assets.go（24631 B）
- 本地 sha1：`a37f5351492c57d873a4b0a97dadf3c711392d67`
- 远端 sha1：`a37f5351492c57d873a4b0a97dadf3c711392d67`，size 24631 ✅
- 提交：`03e005b03fa8493dab6c64ab7ad6a5fb60958f38`
- 备注：末尾无换行（末字节 `}`）；无反斜杠；52 个反引号用于 Go struct tag（`` `json:"..."` ``）。

## 四、约束遵守情况

- 未修改本地这 5 个文件；本地原件哈希与目标 blob sha1 一致。
- 未推送二进制、截图、字库（.bin）、zip、编译产物或任何凭据。
- 未改动仓库其他文件；未使用强制推送。
- 令牌 / 口令未写入仓库、HTML、日志或本报告。

## 五、剩余问题与范围说明

- **无阻塞项**：本次 5 个文件已全部落地并核验一致。
- **范围外文件**：`native.go`（77507 B）此前也未推，但**不在本次 5 文件清单内**，未处理，留待后续任务。
- 通道限制：当前 VM 无本地 git/gh 凭据，后续如需直连推送需先在本地配置认证；本次所有写入均经已授权的 GitHub OAuth MCP 连接器完成。
