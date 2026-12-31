#!/bin/bash
# 六书 2.12 全量回归矩阵：2.1–2.11 全矩阵 + 2.12 底层能力测试（解释器/原生逐字节）+ 六目标校验 + Windows 引擎交叉构建 + race/vet
set -u
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$ROOT"
BIN="$ROOT/六书完美移植/引擎/六书2/bin/六书_linux"
DIR="$ROOT/六书文档"
TEST="$DIR/六书2.12_底层能力测试.ls"
TMP="$(mktemp -d)"
FAIL=0

echo "== 1. 2.1–2.11 全量回归 =="
bash "$ROOT/工作区/2.11/run_matrix211.sh" || FAIL=1

echo "== 2. 六书 2.12 底层能力测试 =="
if timeout 120 "$BIN" --测试 "$TEST" > "$TMP/m212_test.log" 2>&1; then
  echo "PASS  2.12 --测试 ($(tail -1 "$TMP/m212_test.log"))"
else
  echo "FAIL  2.12 --测试"; tail -20 "$TMP/m212_test.log"; FAIL=1
fi
if timeout 120 "$BIN" "$TEST" > "$TMP/m212_interp.out" 2>&1; then
  echo "PASS  2.12 解释器"
else
  echo "FAIL  2.12 解释器"; tail -20 "$TMP/m212_interp.out"; FAIL=1
fi
if "$BIN" --原生编译 "$TEST" "$TMP/m212_linux" > "$TMP/m212_compile.log" 2>&1 && timeout 120 "$TMP/m212_linux" > "$TMP/m212_native.out" 2>&1; then
  if diff -q "$TMP/m212_interp.out" "$TMP/m212_native.out" >/dev/null; then
    echo "PASS  2.12 linux-x64 原生编译（与解释器输出逐字节一致）"
  else
    echo "FAIL  2.12 linux-x64 原生输出与解释器不一致"; diff "$TMP/m212_interp.out" "$TMP/m212_native.out" | head; FAIL=1
  fi
else
  echo "FAIL  2.12 linux-x64 原生编译"; tail -10 "$TMP/m212_compile.log"; FAIL=1
fi

echo "== 3. 2.12 六目标产物格式与架构校验 =="
for target in linux-x64 linux-arm64 windows-x64 windows-arm64 darwin-x64 darwin-arm64; do
  out="$TMP/m212_${target}"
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
    if [ "$target" = windows-x64 ]; then
      if /opt/go/bin/go version -m "$out" | grep -q 'GOOS=windows' && /opt/go/bin/go version -m "$out" | grep -q 'GOARCH=amd64'; then
        echo "PASS  windows-x64 构建信息 GOOS/GOARCH 正确"
      else
        echo "FAIL  windows-x64 构建信息缺少 GOOS/GOARCH"; FAIL=1
      fi
    fi
  else
    echo "FAIL  $target 原生编译"; tail -10 "$TMP/compile_${target}.log"; FAIL=1
  fi
done

echo "== 4. Windows 版 2.12 引擎交叉构建 =="
cd "$ROOT/六书完美移植/引擎/六书2" || exit 1
for arch in amd64 arm64; do
  exe="$TMP/六书_windows_${arch}.exe"
  if GOOS=windows GOARCH=$arch CGO_ENABLED=0 /opt/go/bin/go build -o "$exe" . > "$TMP/engine_win_${arch}.log" 2>&1; then
    desc="$(file -b "$exe")"
    if [ "$arch" = amd64 ]; then echo "$desc" | grep -q 'PE32+ executable (console) x86-64'; else echo "$desc" | grep -q 'PE32+ executable (console) Aarch64'; fi
    if [ $? -eq 0 ]; then echo "PASS  Windows 2.12 引擎交叉构建 $arch：$desc"; else echo "FAIL  Windows 引擎格式 $arch：$desc"; FAIL=1; fi
  else
    echo "FAIL  Windows 2.12 引擎交叉构建 $arch"; tail -10 "$TMP/engine_win_${arch}.log"; FAIL=1
  fi
done

echo "== 5. Go 单元测试（race）与 vet =="
if timeout 300 /opt/go/bin/go test -race -run 'TestResolveNativeTargets|TestParseNativeCompileArgs|TestConcurrencyRuntimeUnderRace|TestConcurrentModuleLoadUnderRace|TestUnjoinedThreadErrorPropagatesAtExit|TestLogicalCoreScaleRuntime' -count=1 . > "$TMP/m212_race.log" 2>&1; then
  echo "PASS  go test -race 6 项单测"
else
  echo "FAIL  go test -race"; tail -30 "$TMP/m212_race.log"; FAIL=1
fi
if /opt/go/bin/go vet ./... > "$TMP/m212_vet.log" 2>&1; then
  echo "PASS  go vet ./..."
else
  echo "FAIL  go vet"; cat "$TMP/m212_vet.log"; FAIL=1
fi

rm -rf "$TMP"
if [ $FAIL -eq 0 ]; then echo "ALL_PASS_212"; else echo "HAS_FAIL_212"; exit 1; fi
