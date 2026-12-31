#!/bin/bash
# 六书 2.0 · M2.1b 联机主程序鼠标交互验收：
# 在 Xvfb 里启动「联机主程序.ls」，RCON 切创造并传送到地面，用 xdotool 真实点击鼠标左键挖方块、右键放草方块。
# 断言：客户端日志出现挖掘/放置请求坐标；服务端侧对应坐标分别变成空气 / 草方块。
set -u
cd "$(dirname "$0")/../游戏" || exit 1
ENGINE=../引擎/六书2/bin/六书_linux
DISP=:92
OUT=渲染输出
LOG=../验收/M2.1b_联机交互验收日志.txt
RCON=../工具/rcon_query.py
mkdir -p ../验收
rm -f "$LOG"

Xvfb $DISP -screen 0 1280x720x24 -nolisten tcp >/tmp/liushu_xvfb92.log 2>&1 &
XV=$!
sleep 1
DISPLAY=$DISP $ENGINE 联机主程序.ls >"$LOG" 2>&1 &
GP=$!
cleanup() { kill $GP 2>/dev/null; kill $XV 2>/dev/null; wait $GP 2>/dev/null; wait $XV 2>/dev/null; }
trap cleanup EXIT
export DISPLAY=$DISP

for i in $(seq 1 80); do
  grep -q '已进入原版 26.1.2 服务端' "$LOG" && break
  sleep 0.25
done
grep -q '已进入原版 26.1.2 服务端' "$LOG" || { echo 'FAIL：未进服'; tail -25 "$LOG"; exit 1; }
for i in $(seq 1 40); do
  WID=$(xdotool search --name liushu-mc 2>/dev/null | head -1)
  [ -n "$WID" ] && break
  sleep 0.2
done
[ -n "$WID" ] || { echo 'FAIL：没有窗口'; exit 1; }

for i in $(seq 1 30); do
  python3 "$RCON" list | grep -q Liushu && break
  sleep 0.1
done
echo "切创造：$(python3 "$RCON" 'gamemode creative Liushu')"
echo "传送：$(python3 "$RCON" 'tp Liushu 4.5 78 4.5 0 0')"
sleep 2.5
xdotool windowfocus "$WID"
sleep 0.5

# 鼠标往前下方看（俯仰约 -25 度），准星落在前方两三格的地面，避免挖掉脚下的方块
xdotool mousemove_relative -- 0 160
sleep 0.6
# 左键挖
xdotool click 1
sleep 1.2
MINE_LINE=$(grep '左键挖除请求：' "$LOG" | tail -1)
echo "客户端挖掘日志：$MINE_LINE"
# 立刻从服务端侧核验挖除结果（之后右键可能在同一格放回方块）
MINECHECK=""
if [ -n "$MINE_LINE" ]; then
  MINE_COORD=$(echo "$MINE_LINE" | grep -oP '\[.*\]' | tr -d '[]')
  IFS=', ' read -r MX MY MZ <<< "$MINE_COORD"
  MINECHECK=$(python3 "$RCON" "execute if block $MX $MY $MZ minecraft:air")
  echo "服务端侧即时挖掘核验（$MX,$MY,$MZ 是空气）：$MINECHECK"
fi
# 右键放
xdotool click 3
sleep 1.2
PLACE_LINE=$(grep '右键放置请求：' "$LOG" | tail -1)
echo "客户端放置日志：$PLACE_LINE"
# 再截一张图（F2），保留鼠标操作后的画面
xdotool key F2
sleep 2.0
xdotool key Escape
for i in $(seq 1 30); do kill -0 $GP 2>/dev/null || break; sleep 0.1; done
kill $GP 2>/dev/null; wait $GP 2>/dev/null

python3 - "$LOG" "$RCON" "$MINECHECK" <<'PY'
import re, subprocess, sys
log = open(sys.argv[1], encoding='utf-8', errors='replace').read()
rcon = sys.argv[2]
minecheck = sys.argv[3]
def q(c): return subprocess.check_output([sys.executable, rcon, c], text=True).strip()
m = re.search(r'左键挖除请求：(.+?) \[(-?\d+), (-?\d+), (-?\d+)\]', log)
if not m: print('FAIL：没有找到左键挖除请求日志'); sys.exit(1)
mx, my, mz = map(int, m.groups()[1:])
print('挖掘坐标：', (mx, my, mz), '方块名：', m.group(1))
print('服务端侧挖掘核验（点击后即时）：', minecheck)
r = minecheck
p = re.search(r'右键放置请求：(.+?) \[(-?\d+), (-?\d+), (-?\d+)\]', log)
if not p: print('FAIL：没有找到右键放置请求日志'); sys.exit(1)
px, py, pz = map(int, p.groups()[1:])
print('放置坐标：', (px, py, pz), '方块名：', p.group(1))
r2 = q(f'execute if block {px} {py} {pz} minecraft:grass_block')
print('服务端侧放置核验：', r2)
if 'Test passed' not in r or 'Test passed' not in r2:
    print('FAIL：服务端方块状态未按鼠标交互变化'); sys.exit(1)
print('PASS：M2.1b 联机主程序真实鼠标左键挖、右键放已由原版 26.1.2 服务端执行')
PY