#!/bin/bash
# 六书 2.15 全量回归：2.14 全矩阵 + 2.15 正例（解释器/原生逐字节）+ 15 个静态检查负例 + 六目标校验 + Windows 引擎交叉构建 + race/vet
set -u
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$ROOT"
BIN="$ROOT/六书完美移植/引擎/六书2/bin/六书_linux"
DIR="$ROOT/六书文档"
TEST="$DIR/六书2.15_静态类型检查测试.ls"
CASES="$ROOT/工作区/2.15/static_cases"
TMP="$(mktemp -d)"
FAIL=0

echo "== 1. 2.1–2.14 全量回归 =="
bash "$ROOT/工作区/2.14/run_matrix214.sh" || FAIL=1

echo "== 2. 六书 2.15 静态检查正例 =="
if timeout 120 "$BIN" --静态检查 "$TEST" > "$TMP/m215_sc.log" 2>&1; then
  echo "PASS  2.15 --静态检查 ($(tail -1 "$TMP/m215_sc.log"))"
else
  echo "FAIL  2.15 --静态检查"; cat "$TMP/m215_sc.log"; FAIL=1
fi

echo "== 3. 六书 2.15 正例测试（--测试 / 解释器 / 原生） =="
if timeout 120 "$BIN" --测试 "$TEST" > "$TMP/m215_test.log" 2>&1; then
  echo "PASS  2.15 --测试 ($(tail -1 "$TMP/m215_test.log"))"
else
  echo "FAIL  2.15 --测试"; tail -20 "$TMP/m215_test.log"; FAIL=1
fi
timeout 120 "$BIN" "$TEST" > "$TMP/m215_interp.out" 2>&1 || { echo "FAIL 2.15 解释器"; FAIL=1; }
if "$BIN" --原生编译 "$TEST" "$TMP/m215_linux" > "$TMP/m215_compile.log" 2>&1 && timeout 120 "$TMP/m215_linux" > "$TMP/m215_native.out" 2>&1 && diff -q "$TMP/m215_interp.out" "$TMP/m215_native.out" >/dev/null; then
  echo "PASS  2.15 linux-x64 原生编译（与解释器输出逐字节一致）"
else
  echo "FAIL  2.15 linux-x64 原生编译/输出不一致"; FAIL=1
fi

echo "== 4. 2.15 静态检查负例（15 个） =="
while IFS=$'\t' read -r file exp; do
  [ -z "$file" ] && continue
  out="$("$BIN" --静态检查 "$CASES/$file" 2>&1)"; code=$?
  if [ $code -ne 0 ] && printf '%s' "$out" | grep -qF "$exp"; then
    echo "PASS  负例 $file"
  else
    echo "FAIL  负例 $file（退出码 $code，期望关键字：$exp）"; echo "$out"; FAIL=1
  fi
done < "$CASES/expected.tsv"

echo "== 5. 2.15 六目标产物格式与架构校验 =="
for target in linux-x64 linux-arm64 windows-x64 windows-arm64 darwin-x64 darwin-arm64; do
  out="$TMP/m215_${target}"
  case "$target" in windows-*) out="$out.exe" ;; esac
  if "$BIN" --原生编译 "$TEST" --目标 "$target" "$out" > "$TMP/compile_${target}.log" 2>&1; then
    desc="$(file -b "$out")"; ok=0
    case "$target" in
      linux-x64)    echo "$desc" | grep -q 'ELF 64-bit LSB executable, x86-64' && ok=1 ;;
      linux-arm64)  echo "$desc" | grep -q 'ELF 64-bit LSB executable, ARM aarch64' && ok=1 ;;
      windows-x64)  echo "$desc" | grep -q 'PE32+ executable (console) x86-64' && ok=1 ;;
      windows-arm64) echo "$desc" | grep -q 'PE32+ executable (console) Aarch64' && ok=1 ;;
      darwin-x64)   echo "$desc" | grep -q 'Mach-O 64-bit x86_64 executable' && ok=1 ;;
      darwin-arm64) echo "$desc" | grep -q 'Mach-O 64-bit arm64 executable' && ok=1 ;;
    esac
    if [ $ok -eq 1 ]; then echo "PASS  $target 产物校验：$desc"; else echo "FAIL  $target 产物格式不符：$desc"; FAIL=1; fi
  else
    echo "FAIL  $target 原生编译"; tail -10 "$TMP/compile_${target}.log"; FAIL=1
  fi
done

echo "== 6. Windows 版 2.15 引擎交叉构建 =="
cd "$ROOT/六书完美移植/引擎/六书2" || exit 1
for arch in amd64 arm64; do
  exe="$TMP/六书_windows_${arch}.exe"
  if GOOS=windows GOARCH=$arch CGO_ENABLED=0 /opt/go/bin/go build -o "$exe" . > "$TMP/engine_win_${arch}.log" 2>&1; then
    desc="$(file -b "$exe")"
    if [ "$arch" = amd64 ]; then echo "$desc" | grep -q 'PE32+ executable (console) x86-64'; else echo "$desc" | grep -q 'PE32+ executable (console) Aarch64'; fi
    if [ $? -eq 0 ]; then echo "PASS  Windows 2.15 引擎交叉构建 $arch：$desc"; else echo "FAIL  Windows 引擎格式 $arch：$desc"; FAIL=1; fi
  else
    echo "FAIL  Windows 2.15 引擎交叉构建 $arch"; tail -10 "$TMP/engine_win_${arch}.log"; FAIL=1
  fi
done

echo "== 7. Go 单元测试（含 2.15 静态检查/固定宽度 + race）与 vet =="
if timeout 300 /opt/go/bin/go test -race -run 'TestStaticChecker|TestFixedWidth|TestResolveNativeTargets|TestParseNativeCompileArgs|TestConcurrencyRuntimeUnderRace|TestConcurrentModuleLoadUnderRace|TestUnjoinedThreadErrorPropagatesAtExit|TestLogicalCoreScaleRuntime' -count=1 . > "$TMP/m215_race.log" 2>&1; then
  echo "PASS  go test -race（静态检查/固定宽度 + 原有并发/目标单测）"
else
  echo "FAIL  go test -race"; tail -30 "$TMP/m215_race.log"; FAIL=1
fi
if /opt/go/bin/go vet ./... > "$TMP/m215_vet.log" 2>&1; then echo "PASS  go vet ./..."; else echo "FAIL  go vet"; cat "$TMP/m215_vet.log"; FAIL=1; fi
rm -rf "$TMP"
if [ $FAIL -eq 0 ]; then echo "ALL_PASS_215"; else echo "HAS_FAIL_215"; exit 1; fi
