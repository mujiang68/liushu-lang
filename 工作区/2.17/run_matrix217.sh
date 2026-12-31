#!/bin/bash
# 六书 2.17 全量回归：2.16 全矩阵 + 2.17 正例（解释器/原生逐字节）+ 15 个新静态检查负例 + 六目标校验 + Windows 引擎交叉构建 + race/vet
set -u
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$ROOT"
BIN="$ROOT/六书完美移植/引擎/六书2/bin/六书_linux"
DIR="$ROOT/六书文档"
TEST="$DIR/六书2.17_泛型测试.ls"
CASES="$ROOT/工作区/2.17/static_cases"
TMP="$(mktemp -d)"
FAIL=0

echo "== 1. 2.1–2.16 全量回归 =="
bash "$ROOT/工作区/2.16/run_matrix216.sh" || FAIL=1

echo "== 2. 六书 2.17 版本与静态检查正例 =="
VER="$("$BIN" --版本)"
if [[ "$VER" =~ ^六书\ 2\.([0-9]+)\ ｜\ 引擎\ 2\.[0-9]+\.0\ ｜\ 比特格式\ 1$ ]] && [ "${BASH_REMATCH[1]}" -ge 17 ]; then
  echo "PASS  版本：$VER（2.17 或更新）"
else
  echo "FAIL  版本不符：$VER"; FAIL=1
fi
if timeout 120 "$BIN" --静态检查 "$TEST" > "$TMP/m217_sc.log" 2>&1; then
  if grep -q "推断" "$TMP/m217_sc.log" && grep -q "跨模块 1 个" "$TMP/m217_sc.log"; then
    echo "PASS  2.17 --静态检查 ($(tr '\n' ' ' < "$TMP/m217_sc.log"))"
  else
    echo "FAIL  2.17 --静态检查 输出缺少推断/跨模块统计"; cat "$TMP/m217_sc.log"; FAIL=1
  fi
else
  echo "FAIL  2.17 --静态检查"; cat "$TMP/m217_sc.log"; FAIL=1
fi

echo "== 3. 六书 2.17 正例测试（--测试 / 解释器 / 原生） =="
if timeout 120 "$BIN" --测试 "$TEST" > "$TMP/m217_test.log" 2>&1; then
  echo "PASS  2.17 --测试 ($(tail -1 "$TMP/m217_test.log"))"
else
  echo "FAIL  2.17 --测试"; tail -20 "$TMP/m217_test.log"; FAIL=1
fi
timeout 120 "$BIN" "$TEST" > "$TMP/m217_interp.out" 2>&1 || { echo "FAIL 2.17 解释器"; FAIL=1; }
if "$BIN" --原生编译 "$TEST" "$TMP/m217_linux" > "$TMP/m217_compile.log" 2>&1 && (cd "$TMP" && timeout 120 ./m217_linux > "$TMP/m217_native.out" 2>&1) && diff -q "$TMP/m217_interp.out" "$TMP/m217_native.out" >/dev/null; then
  echo "PASS  2.17 linux-x64 原生编译（与解释器输出逐字节一致，模块已内嵌）"
else
  echo "FAIL  2.17 linux-x64 原生编译/输出不一致"; FAIL=1
fi

echo "== 4. 2.17 静态检查负例（15 个） =="
while IFS=$'\t' read -r file exp; do
  [ -z "$file" ] && continue
  out="$("$BIN" --静态检查 "$CASES/$file" 2>&1)"; code=$?
  if [ $code -ne 0 ] && printf '%s' "$out" | grep -qF "$exp"; then
    echo "PASS  负例 $file"
  else
    echo "FAIL  负例 $file（退出码 $code，期望关键字：$exp）"; echo "$out"; FAIL=1
  fi
done < "$CASES/expected.tsv"

echo "== 5. 2.17 六目标产物格式与架构校验 =="
for target in linux-x64 linux-arm64 windows-x64 windows-arm64 darwin-x64 darwin-arm64; do
  out="$TMP/m217_${target}"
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

echo "== 6. Windows 版 2.17 引擎交叉构建 =="
cd "$ROOT/六书完美移植/引擎/六书2" || exit 1
for arch in amd64 arm64; do
  exe="$TMP/六书_windows_${arch}.exe"
  if GOOS=windows GOARCH=$arch CGO_ENABLED=0 /opt/go/bin/go build -o "$exe" . > "$TMP/engine_win_${arch}.log" 2>&1; then
    desc="$(file -b "$exe")"
    if [ "$arch" = amd64 ]; then echo "$desc" | grep -q 'PE32+ executable (console) x86-64'; else echo "$desc" | grep -q 'PE32+ executable (console) Aarch64'; fi
    if [ $? -eq 0 ]; then echo "PASS  Windows 2.17 引擎交叉构建 $arch：$desc"; else echo "FAIL  Windows 引擎格式 $arch：$desc"; FAIL=1; fi
  else
    echo "FAIL  Windows 2.17 引擎交叉构建 $arch"; tail -10 "$TMP/engine_win_${arch}.log"; FAIL=1
  fi
done

echo "== 7. Go 单元测试（含 2.17 泛型 + race）与 vet =="
if timeout 300 /opt/go/bin/go test -race -run 'TestStaticChecker|TestFixedWidth|TestTypeExpression|TestGenericNullable|TestNonNull|TestGenericAST|TestGenericType|TestTypeUses|TestResolveNativeTargets|TestParseNativeCompileArgs|TestConcurrencyRuntimeUnderRace|TestConcurrentModuleLoadUnderRace|TestUnjoinedThreadErrorPropagatesAtExit|TestLogicalCoreScaleRuntime' -count=1 . > "$TMP/m217_race.log" 2>&1; then
  echo "PASS  go test -race（2.17 泛型 + 2.16/2.15 静态检查 + 原有并发/目标单测）"
else
  echo "FAIL  go test -race"; tail -30 "$TMP/m217_race.log"; FAIL=1
fi
if /opt/go/bin/go vet ./... > "$TMP/m217_vet.log" 2>&1; then echo "PASS  go vet ./..."; else echo "FAIL  go vet"; cat "$TMP/m217_vet.log"; FAIL=1; fi
rm -rf "$TMP"
if [ $FAIL -eq 0 ]; then echo "ALL_PASS_217"; else echo "HAS_FAIL_217"; exit 1; fi
