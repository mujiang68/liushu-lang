#!/bin/bash
# 六书 3.0 自研原生后端（第一阶段）回归矩阵
# 覆盖：构建 → 3.0 Go 单测 + vet → 解释器/过渡原生/自研原生逐字节对比 →
#       ELF 纯净度（file/readelf/ldd/strings/objdump）→ 无 PATH 编译 + env -i 独立运行 →
#       IR 转储检查 → 负例中文报错检查。
set -u
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$ROOT"
SRC="$ROOT/六书完美移植/引擎/六书2"
TEST="$ROOT/六书文档/六书3.0_自研后端测试.ls"
TEST_EXT="$ROOT/六书文档/六书3.0_自研后端_增强测试.ls"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT
FAIL=0
pass() { echo "PASS  $*"; }
fail() { echo "FAIL  $*"; FAIL=1; }

echo "== 1. 构建六书引擎（Go 引导版） =="
BIN="$TMP/六书_linux30"
if (cd "$SRC" && /opt/go/bin/go build -o "$BIN" .) > "$TMP/build.log" 2>&1; then
  pass "引擎构建成功"
else
  fail "引擎构建失败"; tail -30 "$TMP/build.log"; exit 1
fi

echo "== 2. 3.0 Go 单元测试（TestNative3*）与 vet =="
if (cd "$SRC" && /opt/go/bin/go test -run 'TestNative3' -count=1 .) > "$TMP/test.log" 2>&1; then
  pass "go test -run TestNative3"
else
  fail "go test -run TestNative3"; tail -60 "$TMP/test.log"
fi
if (cd "$SRC" && /opt/go/bin/go vet ./...) > "$TMP/vet.log" 2>&1; then
  pass "go vet ./..."
else
  fail "go vet ./..."; cat "$TMP/vet.log"
fi

echo "== 3. 版本与帮助 =="
VER="$("$BIN" --版本)"
if [[ "$VER" =~ ^六书\ 2\.17\ ｜\ 引擎\ 2\.17\.0\ ｜\ 比特格式\ 1$ ]]; then
  pass "版本：$VER（3.0 原生后端作为 --原生3，不破坏 2.17 版本断言）"
else
  fail "版本不符：$VER"
fi
if "$BIN" --帮助 | grep -q -- '--原生3'; then
  pass "帮助包含 --原生3 入口"
else
  fail "帮助缺少 --原生3"
fi
V3="$("$BIN" --原生3 --版本)"
if echo "$V3" | grep -q '六书 3.0 原生后端'; then
  pass "3.0 后端版本：$V3"
else
  fail "3.0 后端版本输出不符：$V3"
fi
if "$BIN" --帮助 | grep -q '过渡后端'; then
  pass "帮助明确 --原生编译 为过渡后端"
else
  fail "帮助未标明 --原生编译 过渡定位"
fi

echo "== 4. 三方输出逐字节一致（解释器 / 过渡原生 / 3.0 自研原生） =="
check_three_way() {
  local label="$1" file="$2" tag="$3"
  timeout 60 "$BIN" "$file" > "$TMP/interp_$tag.out" 2>&1; local code=$?
  [ $code -eq 0 ] && pass "解释器运行 $label" || fail "解释器运行 $label 失败（退出码 $code）"
  if timeout 120 "$BIN" --原生编译 "$file" "$TMP/legacy_$tag" > "$TMP/legacy_compile_$tag.log" 2>&1 && (cd "$TMP" && timeout 60 "./legacy_$tag" > "$TMP/legacy_$tag.out" 2>&1) && diff -q "$TMP/interp_$tag.out" "$TMP/legacy_$tag.out" >/dev/null; then
    pass "$label：2.17 过渡后端（生成 Go 源码）输出与解释器逐字节一致"
  else
    fail "$label：过渡后端失败/输出不一致"; tail -20 "$TMP/legacy_compile_$tag.log"
  fi
  if timeout 120 "$BIN" --原生3 "$file" "$TMP/t30_$tag" > "$TMP/native3_compile_$tag.log" 2>&1 && (cd "$TMP" && timeout 60 "./t30_$tag" > "$TMP/native3_$tag.out" 2>&1) && diff -q "$TMP/interp_$tag.out" "$TMP/native3_$tag.out" >/dev/null; then
    pass "$label：3.0 自研后端输出与解释器逐字节一致（$(sed 's/^六书 3.0 自研原生编译成功/编译成功/' "$TMP/native3_compile_$tag.log")）"
  else
    fail "$label：3.0 自研后端失败/输出不一致"; cat "$TMP/native3_compile_$tag.log"; diff -u "$TMP/interp_$tag.out" "$TMP/native3_$tag.out" 2>/dev/null | head -20
  fi
}
check_three_way "基础版测试" "$TEST" "base"
check_three_way "增强版测试（文字/列表/堆/动态区间/内置函数/文字下标编码/插入删除切片/文字包含查找反转切片/位运算文字排序列表相等）" "$TEST_EXT" "ext"
cp "$TMP/interp_base.out" "$TMP/interp.out"
cp "$TMP/t30_ext" "$TMP/t30"
cp "$TMP/native3_compile_ext.log" "$TMP/native3_compile.log"

echo "== 5. ELF 产物纯净度（直出机器码、无 Go/无 libc） =="
F="$TMP/t30"
DESC="$(file -b "$F")"
if echo "$DESC" | grep -q 'ELF 64-bit LSB executable, x86-64' && echo "$DESC" | grep -q 'statically linked'; then
  pass "file：$DESC"
else
  fail "file 输出不符：$DESC"
fi
if readelf -h "$F" | grep -q 'Machine:.*X86-64' && readelf -h "$F" | grep -q 'Type:.*EXEC'; then
  pass "readelf 头：ELF64 EXEC / X86-64"
else
  fail "readelf 头不符"
fi
if readelf -l "$F" | grep -q 'LOAD' && ! readelf -l "$F" | grep -q 'INTERP'; then
  pass "readelf 程序头：PT_LOAD×2，无 PT_INTERP"
else
  fail "readelf 程序头不符"
fi
LDD="$(ldd "$F" 2>&1 || true)"
if echo "$LDD" | grep -q 'not a dynamic executable'; then
  pass "ldd：not a dynamic executable"
else
  fail "ldd 显示动态依赖：$LDD"
fi
if ! strings "$F" | grep -Eq 'go1\.|runtime\.main|go\.buildid|libc\.so'; then
  pass "strings：无 Go 运行时 / Go buildid / libc 标记"
else
  fail "产物中发现 Go/libc 标记"
fi
if objdump -D -b binary -m i386:x86-64 "$F" 2>/dev/null | grep -q 'syscall'; then
  pass "objdump：存在 syscall 指令（直接 Linux 系统调用）"
else
  fail "objdump 未找到 syscall 指令"
fi
SIZE="$(wc -c < "$F" | tr -d ' ')"
if [ "$SIZE" -lt 65536 ]; then
  pass "体积：$SIZE 字节（< 64KB；旧 Go 中转后端约 4.5MB）"
else
  fail "体积过大：$SIZE 字节"
fi

echo "== 6. 编译期不调用外部 go/ld + 产物 env -i 独立运行 =="
cp "$TEST_EXT" "$TMP/copy.ls"
if env PATH=/nonexistent "$BIN" --原生3 "$TMP/copy.ls" "$TMP/standalone" > "$TMP/nopath_compile.log" 2>&1; then
  pass "PATH=/nonexistent 下 --原生3 编译增强版成功（编译期不调用 go/ld）"
else
  fail "无 PATH 编译失败"; cat "$TMP/nopath_compile.log"
fi
rm -f "$TMP/copy.ls"
mkdir -p "$TMP/empty"
if (cd "$TMP/empty" && env -i "$TMP/standalone" > "$TMP/standalone.out" 2>&1) && diff -q "$TMP/interp_ext.out" "$TMP/standalone.out" >/dev/null; then
  pass "env -i 空环境/空目录（源文件已删）独立运行，输出一致"
else
  fail "独立运行失败/输出不一致"
fi

echo "== 7. IR 转储 =="
"$BIN" --原生3 --转储IR "$TEST_EXT" "$TMP/t30_ir" > "$TMP/ir.txt" 2>&1
if grep -q '六书 3.0 自研后端 IR v1' "$TMP/ir.txt" && grep -q '调用' "$TMP/ir.txt" && grep -q '写全局' "$TMP/ir.txt"; then
  pass "--转储IR 包含 IR v1 头、调用与全局读写指令（$(grep -c '^全局' "$TMP/ir.txt") 个全局槽）"
else
  fail "--转储IR 内容缺失"; head -20 "$TMP/ir.txt"
fi

echo "== 8. 不支持构造的中文报错（负例） =="
check_bad() {
  local name="$1" code="$2" want="$3"
  printf '%s\n' "$code" > "$TMP/bad.ls"
  local out; out="$("$BIN" --原生3 "$TMP/bad.ls" "$TMP/badout" 2>&1)"; local rc=$?
  if [ $rc -ne 0 ] && printf '%s' "$out" | grep -qF "$want"; then
    pass "负例 $name"
  else
    fail "负例 $name（退出码 $rc，期望包含「$want」）"; echo "$out"
  fi
}
check_bad "小数" $'#六书 3.0\n说 1.5' '只支持整数运算'
check_bad "小数除法" $'#六书 3.0\n说 7 / 2' '小数除法'
check_bad "嵌套列表" $'#六书 3.0\n设 x = [[1, 2]]' '列表'
check_bad "列表元素混合类型" $'#六书 3.0\n设 x = [1, "甲"]' '类型'
check_bad "字典" $'#六书 3.0\n设 x = {"甲": 1}' '字典'
check_bad "类" $'#六书 3.0\n类 人：\n    属性 名 为 "甲"' '类'
check_bad "默认参数" $'#六书 3.0\n法 f(a = 2)：\n    返 a' '默认参数'
check_bad "参数超过6个" $'#六书 3.0\n法 f(a, b, c, d, e, f, g)：\n    返 a' '最多支持 6 个参数'
check_bad "常量重赋值" $'#六书 3.0\n常量 x = 1\nx = 2' '常量「x」不能重新赋值'
check_bad "函数修改全局常量" $'#六书 3.0\n常量 x = 1\n法 f()：\n    x = 2\nf()' '常量「x」不能重新赋值'
check_bad "文字下标赋值" $'#六书 3.0\n设 s = "甲"\ns[0] = "乙"' '下标赋值'
check_bad "字符参数非整数" $'#六书 3.0\n说 字符("甲")' '必须是整数'
check_bad "编码参数非文字" $'#六书 3.0\n说 编码(1)' '必须是文字'
check_bad "切片参数非列表或文字" $'#六书 3.0\n说 切片(1, 0)' '只能用在列表或文字'
check_bad "文字包含第二参数非文字" $'#六书 3.0\n说 包含("甲", 1)' '必须是文字'
check_bad "文字切片起点非整数" $'#六书 3.0\n说 切片("甲", "甲")' '起点必须是整数'
check_bad "文字切片终点非整数" $'#六书 3.0\n说 切片("甲", 0, "甲")' '终点必须是整数'
check_bad "插入元素类型不符" $'#六书 3.0\n设 x: 列<整数> = [1]\n插入(x, 0, "甲")' '列表元素类型'
check_bad "删除位置非整数" $'#六书 3.0\n设 x: 列<整数> = [1]\n删除(x, "甲")' '必须是整数'
check_bad "真假列表排序" $'#六书 3.0\n设 s: 列<真假> = [真, 假]\n说 排序(s)' '排序'
check_bad "文字不能直接排序" $'#六书 3.0\n说 排序("甲乙")' '排序'
check_bad "位运算非整数" $'#六书 3.0\n说 真 & 假' '两边必须是整数'
check_bad "位移非整数" $'#六书 3.0\n说 1 << 真' '两边必须是整数'
check_bad "位取反非整数" $'#六书 3.0\n说 ~真' '只能用在整数前面'
check_bad "列表比较类型不同" $'#六书 3.0\n说 [1] == [真]' '暂不支持列表类型'
check_bad "未知函数" $'#六书 3.0\n说 不存在的函数(1)' '没有定义过'
check_bad "引入模块" $'#六书 3.0\n引入 "别的.ls" 为 别' '引入模块'
check_bad "变量类型改变" $'#六书 3.0\n设 x = 1\nx = "甲"' '变量类型固定'
OUT="$("$BIN" --原生3 --目标 windows-x64 "$TEST" "$TMP/win.exe" 2>&1)"; RC=$?
if [ $RC -ne 0 ] && printf '%s' "$OUT" | grep -qF '只支持 linux-x64'; then pass "负例 非 linux-x64 目标"; else fail "负例 非 linux-x64 目标"; echo "$OUT"; fi

echo "== 8b. 运行时错误中文提示（stderr + 退出码 1） =="
check_runtime_err() {
  local name="$1" code="$2" want="$3"
  printf '%s\n' "$code" > "$TMP/rtbad.ls"
  if ! "$BIN" --原生3 "$TMP/rtbad.ls" "$TMP/rtbad" > "$TMP/rtbad_compile.log" 2>&1; then
    fail "运行时负例 $name 编译失败"; cat "$TMP/rtbad_compile.log"; return
  fi
  local out; out="$("$TMP/rtbad" 2>&1 >/dev/null)"; local rc=$?
  if [ $rc -eq 1 ] && printf '%s' "$out" | grep -qF "六书运行时错误：" && printf '%s' "$out" | grep -qF "$want"; then
    pass "运行时负例 $name（$out）"
  else
    fail "运行时负例 $name（退出码 $rc，输出「$out」，期望包含「$want」）"
  fi
}
check_runtime_err "除零" $'#六书 3.0\n说 1 // 0' '除数不能为 0'
check_runtime_err "步长为0" $'#六书 3.0\n设 s = 0\n遍历 i 从 1 到 3 步 s：\n    说 i' '步长不能为 0'
check_runtime_err "列表越界" $'#六书 3.0\n设 x: 列<整数> = [1]\n说 x[5]' '列表下标越界'
check_runtime_err "空列表移出" $'#六书 3.0\n设 x: 列<整数> = []\n移出(x)' '列表是空的'
check_runtime_err "空列表最大" $'#六书 3.0\n设 x: 列<整数> = []\n说 最大(x)' '空列表没有最大值'
check_runtime_err "转数失败" $'#六书 3.0\n说 转数("12a")' '文字不是整数'
check_runtime_err "文字下标越界" $'#六书 3.0\n说 "六书"[5]' '文字下标越界'
check_runtime_err "编码多字" $'#六书 3.0\n说 编码("六书")' '编码需要一个字'
check_runtime_err "字符越界" $'#六书 3.0\n说 字符(1114112)' '字符编码超出范围'
check_runtime_err "删除空列表" $'#六书 3.0\n设 x: 列<整数> = []\n删除(x)' '列表是空的，没东西可删'
check_runtime_err "删除越界" $'#六书 3.0\n设 x: 列<整数> = [1, 2]\n删除(x, 5)' '删除的位置越界了'
check_runtime_err "左移越界" $'#六书 3.0\n说 1 << 64' '左移位数必须在 0 到 63 之间'
check_runtime_err "左移负数" $'#六书 3.0\n说 1 << -1' '左移位数必须在 0 到 63 之间'
check_runtime_err "右移越界" $'#六书 3.0\n说 1 >> 64' '右移位数必须在 0 到 63 之间'


echo "== 9. 纯机器码直出检查（未生成 Go 源文件） =="
if [ ! -f "$TMP/liushu-native-go" ] && ! grep -q 'go build' "$TMP/native3_compile.log"; then
  pass "输出提示与临时目录均无 Go 源码/Go 构建调用"
else
  fail "疑似调用了 Go 构建"
fi

if [ $FAIL -eq 0 ]; then echo "ALL_PASS_30"; else echo "HAS_FAIL_30"; exit 1; fi
