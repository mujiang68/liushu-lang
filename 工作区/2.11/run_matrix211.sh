#!/bin/bash
# 六书 2.11 全量回归矩阵：2.1–2.10 全矩阵 + 2.11 跨平台原生测试 + 六目标产物校验 + Windows 引擎交叉构建 + race/vet
set -u
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$ROOT"
BIN="$ROOT/六书完美移植/引擎/六书2/bin/六书_linux"
DIR="$ROOT/六书文档"
TEST="$DIR/六书2.11_跨平台原生测试.ls"
TMP="$(mktemp -d)"
FAIL=0

echo "== 1. 2.1–2.10 全量回归 =="
bash "$ROOT/工作区/2.10/run_matrix210.sh" || FAIL=1

echo "== 2. 六书 2.11 跨平台原生测试 =="
if timeout 120 "$BIN" --测试 "$TEST" > "$TMP/m211_test.log" 2>&1; then
  echo "PASS  2.11 --测试 ($(tail -1 "$TMP/m211_test.log"))"
else
  echo "FAIL  2.11 --测试"; tail -10 "$TMP/m211_test.log"; FAIL=1
fi
if timeout 120 "$BIN" "$TEST" > "$TMP/m211_interp.out" 2>&1; then
  echo "PASS  2.11 解释器"
else
  echo "FAIL  2.11 解释器"; tail -10 "$TMP/m211_interp.out"; FAIL=1
fi
if "$BIN" --原生编译 "$TEST" "$TMP/m211_linux" > "$TMP/m211_compile.log" 2>&1 && timeout 120 "$TMP/m211_linux" > "$TMP/m211_native.out" 2>&1; then
  if diff -q "$TMP/m211_interp.out" "$TMP/m211_native.out" >/dev/null; then
    echo "PASS  2.11 linux-x64 原生编译（与解释器输出逐字节一致）"
  else
    echo "FAIL  2.11 linux-x64 原生输出与解释器不一致"; diff "$TMP/m211_interp.out" "$TMP/m211_native.out" | head; FAIL=1
  fi
else
  echo "FAIL  2.11 linux-x64 原生编译"; tail -5 "$TMP/m211_compile.log"; FAIL=1
fi

echo "== 3. 六个目标产物格式与架构校验 =="
for target in linux-x64 linux-arm64 windows-x64 windows-arm64 darwin-x64 darwin-arm64; do
  out="$TMP/m211_${target}"
  case "$target" in windows-*) out="$out.exe" ;; esac
  if "$BIN" --原生编译 "$TEST" --目标 "$target" "$out" > "$TMP/compile_${target}.log" 2>&1; then
    desc="$(file -b "$out")"
    ok=0
    case "$target" in
      linux-x64)    echo "$desc" | grep -q 'ELF 64-bit LSB executable, x86-64' && ok=1 ;;
      linux-arm64)  echo "$desc" | grep -q 'ELF 64-bit LSB executable, ARM aarch64' && ok=1 ;;
      windows-x64)  echo "$desc" | grep -q 'PE32+ executable (console) x86-64' && ok=1 ;;
      windows-arm64) echo "$desc" | grep -q 'PE32+ executable (console) Aarch64' && ok=1 ;;
      darwin-x64)   echo "$desc" | grep -q 'Mach-O 64-bit x86_64 executable' && ok=1 ;;
      darwin-arm64) echo "$desc" | grep -q 'Mach-O 64-bit arm64 executable' && ok=1 ;;
    esac
    if [ $ok -eq 1 ]; then
      echo "PASS  $target 产物校验：$desc"
    else
      echo "FAIL  $target 产物格式不符：$desc"; FAIL=1
    fi
    if [ "${target%%-*}" = windows ] && [ "$target" = windows-x64 ]; then
      if /opt/go/bin/go version -m "$out" | grep -q 'GOOS=windows' && /opt/go/bin/go version -m "$out" | grep -q 'GOARCH=amd64'; then
        echo "PASS  windows-x64 构建信息 GOOS/GOARCH 正确"
      else
        echo "FAIL  windows-x64 构建信息缺少 GOOS/GOARCH"; FAIL=1
      fi
    fi
  else
    echo "FAIL  $target 原生编译"; tail -5 "$TMP/compile_${target}.log"; FAIL=1
  fi
done

echo "== 4. Windows 默认输出后缀与 --目标=写法 =="
mkdir -p "$TMP/命名测试"
cp "$TEST" "$TMP/命名测试/跨平台测试.ls"
if (cd "$TMP/命名测试" && "$BIN" --原生编译 --目标=windows-x64 "跨平台测试.ls" > "$TMP/naming.log" 2>&1) && [ -s "$TMP/命名测试/跨平台测试.exe" ] && file -b "$TMP/命名测试/跨平台测试.exe" | grep -q 'PE32+ executable (console) x86-64'; then
  echo "PASS  windows-x64 未写输出路径时自动生成 .exe"
else
  echo "FAIL  windows-x64 默认输出命名"; cat "$TMP/naming.log"; FAIL=1
fi

echo "== 5. 非法目标 / 缺少目标名中文报错 =="
"$BIN" --原生编译 --目标 win98 "$TEST" > "$TMP/bad_target.log" 2>&1
code=$?
if [ $code -eq 2 ] && grep -q '不支持的原生编译目标' "$TMP/bad_target.log"; then
  echo "PASS  未知目标返回 2 并给中文提示"
else
  echo "FAIL  未知目标处理（退出码 $code）"; cat "$TMP/bad_target.log"; FAIL=1
fi
"$BIN" --原生编译 --目标 > "$TMP/missing_target.log" 2>&1
code=$?
if [ $code -eq 2 ] && grep -q '缺少目标名' "$TMP/missing_target.log"; then
  echo "PASS  缺少目标名返回 2 并给中文提示"
else
  echo "FAIL  缺少目标名处理（退出码 $code）"; cat "$TMP/missing_target.log"; FAIL=1
fi

echo "== 6. Windows 版六书引擎交叉构建 =="
cd "$ROOT/六书完美移植/引擎/六书2" || exit 1
for arch in amd64 arm64; do
  exe="$TMP/六书_windows_${arch}.exe"
  if GOOS=windows GOARCH=$arch CGO_ENABLED=0 /opt/go/bin/go build -o "$exe" . > "$TMP/engine_win_${arch}.log" 2>&1; then
    desc="$(file -b "$exe")"
    if [ "$arch" = amd64 ]; then echo "$desc" | grep -q 'PE32+ executable (console) x86-64'; else echo "$desc" | grep -q 'PE32+ executable (console) Aarch64'; fi
    if [ $? -eq 0 ]; then echo "PASS  Windows 引擎交叉构建 $arch：$desc"; else echo "FAIL  Windows 引擎格式 $arch：$desc"; FAIL=1; fi
  else
    echo "FAIL  Windows 引擎交叉构建 $arch"; tail -10 "$TMP/engine_win_${arch}.log"; FAIL=1
  fi
done

echo "== 7. Go 单元测试（race）与 vet =="
if timeout 300 /opt/go/bin/go test -race -run 'TestResolveNativeTargets|TestParseNativeCompileArgs|TestConcurrencyRuntimeUnderRace|TestConcurrentModuleLoadUnderRace|TestUnjoinedThreadErrorPropagatesAtExit|TestLogicalCoreScaleRuntime' -count=1 . > "$TMP/m211_race.log" 2>&1; then
  echo "PASS  go test -race 6 项单测（含 2.11 目标解析与 1024 线程）"
else
  echo "FAIL  go test -race"; tail -30 "$TMP/m211_race.log"; FAIL=1
fi
if /opt/go/bin/go vet ./... > "$TMP/m211_vet.log" 2>&1; then
  echo "PASS  go vet ./..."
else
  echo "FAIL  go vet"; cat "$TMP/m211_vet.log"; FAIL=1
fi

rm -rf "$TMP"
if [ $FAIL -eq 0 ]; then echo "ALL_PASS_211"; else echo "HAS_FAIL_211"; exit 1; fi
