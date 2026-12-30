#!/bin/bash
# 六书 2.8 全量回归矩阵：2.1–2.7 全部测试 + 2.8 性能优化语义测试
# 每个测试：--测试 解释器退出码 0；直接运行解释器输出 == 原生编译产物输出（逐字节）
cd /home/user/Doubao/chats/38462235180429826/六书完美移植/游戏
BIN=../引擎/六书2/bin/六书_linux
DIR=../../六书文档
FAIL=0
check_one() {
  local t="$1" tag="$2"
  local tout iout nout trc irc crc nrc
  tout=$($BIN --测试 $DIR/$t.ls 2>&1); trc=$?
  iout=$($BIN $DIR/$t.ls 2>&1); irc=$?
  $BIN --原生编译 $DIR/$t.ls /tmp/n28_$tag >/dev/null 2>&1; crc=$?
  nout=$(/tmp/n28_$tag 2>&1); nrc=$?
  if [ $trc -eq 0 ] && [ $irc -eq 0 ] && [ $crc -eq 0 ] && [ $nrc -eq 0 ] && [ "$iout" == "$nout" ]; then
    echo "PASS  $t (--测试=0 解释器=0 原生=0 输出一致)"
  else
    echo "FAIL  $t trc=$trc irc=$irc crc=$crc nrc=$nrc"; FAIL=1
    echo "--- I:"; echo "$iout" | head -5; echo "--- N:"; echo "$nout" | head -5
  fi
}
echo "== 六书 2.1–2.4 =="
for t in 六书2.1_新特性测试 六书2.1_原生综合测试 六书2.2_匹配测试 六书2.2_异常测试 六书2.2_接口测试 六书2.2_边界测试 六书2.2_进阶边界测试 六书2.2_默认值作用域测试 六书2.3_常量与解构测试 六书2.4_运算符重载测试 六书2.4_运算符重载补充测试; do
  check_one "$t" "2x_$(basename $t)"
done
echo "== 六书 2.5 =="
for t in 六书2.5_模块系统测试 六书2.5_扩展协议测试 示例库/几何/测试 示例库/统计/测试; do
  check_one "$t" "25_$(basename $t)"
done
echo "== 六书 2.6 =="
for t in 六书2.6_英文关键字测试 六书2.6_增强赋值测试 六书2.6_推导式测试 六书2.6_报错建议测试; do
  check_one "$t" "26_$(basename $t)"
done
echo "== 六书 2.7 =="
for t in 六书2.7_性能优化语义测试; do
  check_one "$t" "27_$(basename $t)"
done
echo "== 六书 2.8 =="
for t in 六书2.8_性能优化语义测试; do
  check_one "$t" "28_$(basename $t)"
done
# 示例程序回归（2.1 原生基准）
iout=$($BIN $DIR/六书2.1_原生基准.ls 2>&1); $BIN --原生编译 $DIR/六书2.1_原生基准.ls /tmp/n28_bench >/dev/null 2>&1; nout=$(/tmp/n28_bench 2>&1)
i1=$(echo "$iout" | head -1); n1=$(echo "$nout" | head -1)
if [ "$i1" == "$n1" ] && [[ "$nout" == *"和=50000005000000"* ]]; then echo "PASS  六书2.1_原生基准 (输出和值一致: $i1)"; else echo "FAIL  六书2.1_原生基准: I=$iout N=$nout"; FAIL=1; fi
if [ $FAIL -eq 0 ]; then echo "ALL_PASS"; else echo "HAS_FAIL"; exit 1; fi
