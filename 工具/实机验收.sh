#!/bin/bash
# 六书 2.0 · M1.4 实机验收：
# 在 Xvfb 虚拟 X11 显示里启动真正的窗口主程序，用 xdotool 模拟键鼠，
# 由游戏自身 F2 保存整帧截图，并保留终端日志与外部 X11 截屏作为独立证据。
set -u
cd "$(dirname "$0")/../游戏" || exit 1
ENGINE=../引擎/六书2/bin/六书_linux
DISP=:97
OUT=渲染输出
LOG=../验收/M1.4_实机验收日志.txt
mkdir -p ../验收 "$OUT"
rm -f "$OUT"/实机_*.png "$OUT"/M1.4_*.png "$LOG"

Xvfb $DISP -screen 0 1280x720x24 -nolisten tcp >/tmp/liushu_xvfb97.log 2>&1 &
XV=$!
sleep 1
DISPLAY=$DISP $ENGINE 主程序.ls >"$LOG" 2>&1 &
GP=$!
cleanup() { kill $GP 2>/dev/null; kill $XV 2>/dev/null; wait $GP 2>/dev/null; wait $XV 2>/dev/null; }
trap cleanup EXIT

export DISPLAY=$DISP
WID=""
for i in $(seq 1 40); do
  WID=$(xdotool search --name liushu-mc 2>/dev/null | head -1)
  [ -n "$WID" ] && break
  sleep 0.5
done
if [ -z "$WID" ]; then echo "FAIL：没有找到六书窗口"; tail -20 "$LOG"; exit 1; fi
echo "窗口已出现：$WID"
sleep 4.5
xdotool windowfocus "$WID"
sleep 0.8

# 1. 选 4 号圆石，右键放置到准星所指方块旁
xdotool key 4; sleep 1.2
xdotool click 3; sleep 1.6
xdotool key F2; sleep 2.4

# 2. 左键挖掉刚放下的圆石
xdotool click 1; sleep 1.6
xdotool key F2; sleep 2.4

# 3. 再放回圆石，切 6 号云杉木板并再放一块
xdotool click 3; sleep 1.5
xdotool key 6; sleep 1.0
xdotool click 3; sleep 1.6
xdotool key F2; sleep 2.4

# 4. 鼠标转视角（按住锁定指针，横移/纵移改变偏航与俯仰）
xdotool mousemove_relative -- 300 -60; sleep 1.3
xdotool key F2; sleep 2.4

# 5. 键盘 D 右移 + 空格起跳
xdotool keydown d; sleep 1.1; xdotool keyup d
xdotool key space; sleep 0.35
xdotool key F2; sleep 2.4

# 6. F3 隐藏 HUD 后再截一张干净场景
xdotool key F3; sleep 1.2
xdotool key F2; sleep 2.4
xdotool key F3; sleep 1.0

# 7. 外部 X11 整屏截屏：独立证明这是真正的 X11 窗口，不是脚本直接往文件里画图
import -window root "$OUT/M1.4_X11窗口外部截屏.png"

# 8. Esc 退出，检查进程正常结束
xdotool key Escape
for i in $(seq 1 20); do
  kill -0 $GP 2>/dev/null || break
  sleep 0.25
done
if kill -0 $GP 2>/dev/null; then echo "FAIL：按 Esc 后进程未退出"; kill $GP; exit 1; fi
wait $GP; CODE=$?
echo "进程退出码：$CODE"
echo '--- 关键日志 ---'
grep -E '渲染器|出生点|放置方块|挖掉方块|截图已保存|运行中|游戏正常结束' "$LOG" | cut -c1-220
echo '--- 产物 ---'
ls -lh "$OUT"/实机_*.png "$OUT"/M1.4_*.png 2>/dev/null

OK=1
for f in 实机_1.png 实机_2.png 实机_3.png 实机_4.png 实机_5.png 实机_6.png M1.4_X11窗口外部截屏.png; do
  [ -s "$OUT/$f" ] || { echo "FAIL：缺少 $f"; OK=0; }
done
grep -q '放置方块：圆石' "$LOG" || { echo "FAIL：日志没有放置圆石"; OK=0; }
grep -q '挖掉方块：圆石' "$LOG" || { echo "FAIL：日志没有挖掉圆石"; OK=0; }
grep -q '放置方块：云杉木板' "$LOG" || { echo "FAIL：日志没有放置云杉木板"; OK=0; }
grep -q '游戏正常结束' "$LOG" || { echo "FAIL：日志没有正常结束"; OK=0; }
[ "$OK" = 1 ] && echo 'M1.4 实机验收：通过' || { echo 'M1.4 实机验收：失败'; exit 1; }
