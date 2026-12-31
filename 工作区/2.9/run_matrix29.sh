#!/bin/bash
# 六书 2.9 全量回归矩阵：2.1–2.8 旧矩阵 + 2.9 多线程测试（--测试/解释器/原生逐字节一致）
# + 2.9 原生并发竞态单测 + go vet + 原生并行加速演示冒烟
set -u
ROOT=/home/user/Doubao/chats/38462235180429826
cd "$ROOT"
BIN="$ROOT/六书完美移植/引擎/六书2/bin/六书_linux"
DIR="$ROOT/六书文档"
FAIL=0

echo "== 1. 旧版本 2.1–2.8 全量回归 =="
bash "$ROOT/工作区/2.8/run_matrix28.sh" || FAIL=1

echo "== 2. 六书 2.9 多线程测试 =="
TEST="$DIR/六书2.9_多线程测试.ls"
if timeout 120 "$BIN" --测试 "$TEST" > /tmp/m29_test.log 2>&1; then
  echo "PASS  2.9 --测试 ($(tail -1 /tmp/m29_test.log))"
else
  echo "FAIL  2.9 --测试"; tail -10 /tmp/m29_test.log; FAIL=1
fi
if timeout 120 "$BIN" "$TEST" > /tmp/m29_interp.out 2>&1; then
  echo "PASS  2.9 解释器"
else
  echo "FAIL  2.9 解释器"; tail -10 /tmp/m29_interp.out; FAIL=1
fi
if "$BIN" --原生编译 "$TEST" /tmp/m29_native > /tmp/m29_compile.log 2>&1 && timeout 120 /tmp/m29_native > /tmp/m29_native.out 2>&1; then
  if diff -q /tmp/m29_interp.out /tmp/m29_native.out >/dev/null; then
    echo "PASS  2.9 原生编译（与解释器输出逐字节一致）"
  else
    echo "FAIL  2.9 原生编译输出与解释器不一致"; diff /tmp/m29_interp.out /tmp/m29_native.out | head; FAIL=1
  fi
else
  echo "FAIL  2.9 原生编译"; cat /tmp/m29_compile.log | tail -5; FAIL=1
fi

echo "== 3. 并行加速演示（原生编译，2 线程） =="
if "$BIN" --原生编译 "$ROOT/工作区/2.9/并行加速演示.ls" /tmp/m29_parallel >/tmp/m29_parallel_compile.log 2>&1 && timeout 60 /tmp/m29_parallel > /tmp/m29_parallel.out 2>&1; then
  cat /tmp/m29_parallel.out
  if grep -q '校验和 = 360000003' /tmp/m29_parallel.out; then
    echo "PASS  并行加速演示校验和正确"
  else
    echo "FAIL  并行加速演示校验和不对"; FAIL=1
  fi
else
  echo "FAIL  并行加速演示"; tail -5 /tmp/m29_parallel_compile.log; FAIL=1
fi

echo "== 4. Go 竞态检测与静态检查 =="
cd "$ROOT/六书完美移植/引擎/六书2" || exit 1
if timeout 300 /opt/go/bin/go test -race -run 'TestConcurrencyRuntimeUnderRace|TestConcurrentModuleLoadUnderRace|TestUnjoinedThreadErrorPropagatesAtExit' -count=1 . > /tmp/m29_race.log 2>&1; then
  echo "PASS  go test -race 3 项并发单测"
else
  echo "FAIL  go test -race"; tail -30 /tmp/m29_race.log; FAIL=1
fi
if /opt/go/bin/go vet ./... > /tmp/m29_vet.log 2>&1; then
  echo "PASS  go vet ./..."
else
  echo "FAIL  go vet"; cat /tmp/m29_vet.log; FAIL=1
fi

if [ $FAIL -eq 0 ]; then echo "ALL_PASS_29"; else echo "HAS_FAIL_29"; exit 1; fi
