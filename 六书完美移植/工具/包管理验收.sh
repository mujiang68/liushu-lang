#!/usr/bin/env bash
# 六书 2.6 B · 包管理器验收：打包 / 安装 / 包列表 / 移除 / 依赖检查 全流程真实跑通。
# 覆盖规格 §2 的 8 个验收点：打包、安装、引入运行、包列表、移除、依赖未满足打包失败、
# 损坏 zip 安装失败、打包缺失目录失败；另附旧 CLI（--版本 / --检查）回归。
set -u

HERE="$(cd "$(dirname "$0")" && pwd)"
# 正式目录（六书完美移植/工具/ → ../引擎/六书2）与并行副本（工作区/2.6/agentB/工具/ → ../引擎_六书2）都支持
if [ -d "$HERE/../引擎/六书2" ]; then
	ENGINE="$(cd "$HERE/../引擎/六书2" && pwd)"
else
	ENGINE="$(cd "$HERE/../引擎_六书2" && pwd)"
fi
BIN="$ENGINE/bin/六书_linux"

PASS=0
FAIL=0
ok()  { PASS=$((PASS + 1)); echo "  ✔ $1"; }
bad() { FAIL=$((FAIL + 1)); echo "  ✘ $1"; }

# 构建副本引擎
echo "== 构建引擎 =="
cd "$ENGINE" || exit 1
if ! go build -o "$BIN" .; then
	echo "包管理验收 FAIL：引擎构建失败"
	exit 1
fi
ok "引擎构建成功：$BIN"

TMP="$(mktemp -d "$HERE/_验收临时.XXXXXX")"
trap 'rm -rf "$TMP"' EXIT
PROJ="$TMP/proj"
LIB="$TMP/lib"
mkdir -p "$PROJ" "$LIB"
LOG="$TMP/step.log"

# 1. 新建库（复用既有 --新建库 脚手架），再改写清单与入口
echo "== 1. 新建库 =="
cd "$PROJ"
"$BIN" --新建库 样例包 >"$LOG" 2>&1
code=$?
if [ $code -eq 0 ]; then ok "--新建库 退出码 0"; else bad "--新建库 退出码 $code"; cat "$LOG"; fi

cat > "$PROJ/样例包/六书包.json" <<'EOF'
{"名称":"样例包","版本":"1.0.0","入口":"主.ls","说明":"验收示例包","六书":"2.5"}
EOF
cat > "$PROJ/样例包/主.ls" <<'EOF'
#六书 2.5
模块 样例包
法 打招呼(名字 = "世界") -> 文：
    返 "你好，" + 名字
导出 打招呼
EOF
ok "清单与入口已写好"

# 2. 打包：生成 .lsu
echo "== 2. 打包 =="
"$BIN" --打包 样例包 >"$LOG" 2>&1
code=$?
if [ $code -eq 0 ]; then ok "--打包 退出码 0"; else bad "--打包 退出码 $code"; cat "$LOG"; fi
if grep -q "已打包" "$LOG"; then ok "输出含「已打包」"; else bad "输出缺少「已打包」"; cat "$LOG"; fi
if [ -f "$PROJ/样例包-1.0.0.lsu" ]; then ok ".lsu 文件存在：样例包-1.0.0.lsu"; else bad ".lsu 文件不存在"; fi

# 3. 安装到 <tmp>/lib
echo "== 3. 安装 =="
"$BIN" --安装 "$PROJ/样例包-1.0.0.lsu" "$LIB" >"$LOG" 2>&1
code=$?
if [ $code -eq 0 ]; then ok "--安装 退出码 0"; else bad "--安装 退出码 $code"; cat "$LOG"; fi
if grep -q "已安装" "$LOG"; then ok "输出含「已安装」"; else bad "输出缺少「已安装」"; cat "$LOG"; fi
if [ -f "$LIB/样例包/主.ls" ]; then ok "包目录已解压：$LIB/样例包/主.ls"; else bad "包目录未解压"; fi

# 4. 在 proj 写程序引入包并真实运行，证明安装后的包能被「引入」找到、可调用
echo "== 4. 引入并运行 =="
cat > "$PROJ/用包.ls" <<'EOF'
#六书 2.5
引入 "样例包" 为 p
说 p.打招呼("六书")
EOF
env 六书路径="$LIB" "$BIN" 用包.ls >"$LOG" 2>&1
code=$?
if [ $code -eq 0 ]; then ok "运行包内函数退出码 0"; else bad "运行包内函数退出码 $code"; cat "$LOG"; fi
if grep -q "你好，六书" "$LOG"; then ok "程序输出「你好，六书」"; else bad "程序输出不符合预期"; cat "$LOG"; fi

# 5. 包列表能看到
echo "== 5. 包列表 =="
env 六书路径="$LIB" "$BIN" --包列表 >"$LOG" 2>&1
code=$?
if [ $code -eq 0 ]; then ok "--包列表 退出码 0"; else bad "--包列表 退出码 $code"; cat "$LOG"; fi
if grep -q "样例包" "$LOG"; then ok "列表含「样例包」"; else bad "列表缺少「样例包」"; cat "$LOG"; fi
if grep -q "v1.0.0" "$LOG"; then ok "列表含版本 v1.0.0"; else bad "列表缺少 v1.0.0"; cat "$LOG"; fi

# 6. 移除后目录消失、列表看不到
echo "== 6. 移除 =="
cd "$TMP"
env 六书路径="$LIB" "$BIN" --移除 样例包 >"$LOG" 2>&1
code=$?
if [ $code -eq 0 ]; then ok "--移除 退出码 0"; else bad "--移除 退出码 $code"; cat "$LOG"; fi
if grep -q "已移除" "$LOG"; then ok "输出含「已移除」"; else bad "输出缺少「已移除」"; cat "$LOG"; fi
if [ ! -d "$LIB/样例包" ]; then ok "包目录已删除"; else bad "包目录仍存在"; fi
env 六书路径="$LIB" "$BIN" --包列表 >"$LOG" 2>&1
if ! grep -q "样例包" "$LOG"; then ok "移除后列表不再含「样例包」"; else bad "移除后列表仍含「样例包」"; cat "$LOG"; fi
if grep -q "没有找到已安装的库" "$LOG"; then ok "空列表提示正确"; else bad "空列表提示不正确"; cat "$LOG"; fi

# 7. 依赖不满足时 --打包 应失败（退出码 1，列出缺失项）
echo "== 7. 依赖未满足打包失败 =="
mkdir -p "$TMP/坏包"
cat > "$TMP/坏包/六书包.json" <<'EOF'
{"名称":"坏包","版本":"0.1.0","入口":"主.ls","依赖":{"不存在包":">=1.0.0"}}
EOF
echo '法 X()：返 1' > "$TMP/坏包/主.ls"
cd "$TMP"
"$BIN" --打包 坏包 >"$LOG" 2>&1
code=$?
if [ $code -eq 1 ]; then ok "缺依赖打包退出码 1"; else bad "缺依赖打包退出码 $code（应为 1）"; cat "$LOG"; fi
if grep -q "缺失" "$LOG"; then ok "输出列出缺失依赖"; else bad "输出未列出缺失依赖"; cat "$LOG"; fi

# 8. 安装损坏的 zip 应失败
echo "== 8. 损坏 zip 安装失败 =="
echo "not a real zip" > "$TMP/坏.lsu"
"$BIN" --安装 "$TMP/坏.lsu" "$TMP/坏lib" >"$LOG" 2>&1
code=$?
if [ $code -eq 1 ]; then ok "损坏包安装退出码 1"; else bad "损坏包安装退出码 $code（应为 1）"; cat "$LOG"; fi
if grep -q "损坏" "$LOG"; then ok "输出提示 zip 损坏"; else bad "输出未提示损坏"; cat "$LOG"; fi

# 9. 打包缺失目录应失败
echo "== 9. 打包缺失目录失败 =="
"$BIN" --打包 "$TMP/不存在目录" >"$LOG" 2>&1
code=$?
if [ $code -eq 1 ]; then ok "缺失目录打包退出码 1"; else bad "缺失目录打包退出码 $code（应为 1）"; cat "$LOG"; fi
if grep -q "不存在" "$LOG"; then ok "输出提示目录不存在"; else bad "输出未提示目录不存在"; cat "$LOG"; fi

# 10. 旧 CLI 回归：--版本 / --检查 不受新 hook 影响
echo "== 10. 旧 CLI 回归 =="
"$BIN" --版本 >"$LOG" 2>&1
code=$?
if [ $code -eq 0 ]; then ok "--版本 退出码 0"; else bad "--版本 退出码 $code"; cat "$LOG"; fi
printf '#六书 2.5\n说 "回归"\n' > "$TMP/chk.ls"
"$BIN" --检查 "$TMP/chk.ls" >"$LOG" 2>&1
code=$?
if [ $code -eq 0 ]; then ok "--检查 退出码 0"; else bad "--检查 退出码 $code"; cat "$LOG"; fi
if grep -q "语法检查：通过" "$LOG"; then ok "--检查 语法通过"; else bad "--检查 未通过"; cat "$LOG"; fi

echo "----------------------------------------"
if [ "$FAIL" -eq 0 ]; then
	echo "包管理验收 PASS（$PASS 项通过）"
	exit 0
else
	echo "包管理验收 FAIL（$FAIL 项失败，$PASS 项通过）"
	exit 1
fi
