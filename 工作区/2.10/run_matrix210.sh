#!/bin/bash
# 六书 2.10 全量回归矩阵：2.1–2.9 全矩阵 + 2.10 逻辑核扩展测试（解释器/原生逐字节一致）+ 1024 线程竞态单测 + vet
set -u
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$ROOT"
BIN="$ROOT/六书完美移植/引擎/六书2/bin/六书_linux"
DIR="$ROOT/六书文档"
FAIL=0

echo "== 1. 2.1–2.9 全量回归 =="
bash "$ROOT/工作区/2.9/run_matrix29.sh" || FAIL=1

echo "== 2. 六书 2.10 逻辑核扩展测试 =="
TEST="$DIR/六书2.10_逻辑核扩展测试.ls"
if timeout 120 "$BIN" --测试 "$TEST" > /tmp/m210_test.log 2>&1; then
  echo "PASS  2.10 --测试 ($(tail -1 /tmp/m210_test.log))"
else
  echo "FAIL  2.10 --测试"; tail -10 /tmp/m210_test.log; FAIL=1
fi
if timeout 120 "$BIN" "$TEST" > /tmp/m210_interp.out 2>&1; then
  echo "PASS  2.10 解释器"
else
  echo "FAIL  2.10 解释器"; tail -10 /tmp/m210_interp.out; FAIL=1
fi
if "$BIN" --原生编译 "$TEST" /tmp/m210_native > /tmp/m210_compile.log 2>&1 && timeout 120 /tmp/m210_native > /tmp/m210_native.out 2>&1; then
  if diff -q /tmp/m210_interp.out /tmp/m210_native.out >/dev/null; then
    echo "PASS  2.10 原生编译（与解释器输出逐字节一致）"
  else
    echo "FAIL  2.10 原生编译输出与解释器不一致"; diff /tmp/m210_interp.out /tmp/m210_native.out | head; FAIL=1
  fi
else
  echo "FAIL  2.10 原生编译"; tail -5 /tmp/m210_compile.log; FAIL=1
fi

echo "== 3. Go 竞态检测与静态检查 =="
cd "$ROOT/六书完美移植/引擎/六书2" || exit 1
if timeout 300 /opt/go/bin/go test -race -run 'TestConcurrencyRuntimeUnderRace|TestConcurrentModuleLoadUnderRace|TestUnjoinedThreadErrorPropagatesAtExit|TestLogicalCoreScaleRuntime' -count=1 . > /tmp/m210_race.log 2>&1; then
  echo "PASS  go test -race 4 项并发单测（含 1024 线程）"
else
  echo "FAIL  go test -race"; tail -30 /tmp/m210_race.log; FAIL=1
fi
if /opt/go/bin/go vet ./... > /tmp/m210_vet.log 2>&1; then
  echo "PASS  go vet ./..."
else
  echo "FAIL  go vet"; cat /tmp/m210_vet.log; FAIL=1
fi

if [ $FAIL -eq 0 ]; then echo "ALL_PASS_210"; else echo "HAS_FAIL_210"; exit 1; fi
