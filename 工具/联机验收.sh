#!/bin/bash
# 六书 2.0 · M2.0 原版联机实机验收：
# 在 Xvfb 里启动「联机主程序.ls」，直连本机官方 26.1.2 离线模式服务端（协议 775），
# 用 xdotool 真实按键移动/转视角，通过 RCON 查询服务端侧玩家坐标确认位置包真的生效，
# 并保留游戏自身 F2 截图、外部 X11 截屏、终端日志。
set -u
cd "$(dirname "$0")/../游戏" || exit 1
ENGINE=../引擎/六书2/bin/六书_linux
DISP=:96
OUT=渲染输出
LOG=../验收/M2.0_联机实机验收日志.txt
RCON=../工具/rcon_query.py
mkdir -p ../验收 "$OUT"
rm -f "$OUT"/联机实机_*.png "$OUT"/M2.0_*.png "$LOG"

# 确认官方服务端在线；不在则启动
if ! python3 "$RCON" list >/tmp/liushu_rcon_probe.txt 2>&1; then
  echo "官方服务端未运行，尝试启动…"
  (cd ../官方资源/服务端 && /home/user/Doubao/chats/38462235180429826/移植试验/mc26.1.2/jre25/bin/java -Xms512M -Xmx1024M -jar server.jar nogui >>/tmp/liushu_official_server.log 2>&1 & echo $! > /tmp/liushu_official_server.pid)
  for i in $(seq 1 40); do sleep 0.5; python3 "$RCON" list >/dev/null 2>&1 && break; done
fi
echo "服务端在线检查：$(python3 "$RCON" list)"

Xvfb $DISP -screen 0 1280x720x24 -nolisten tcp >/tmp/liushu_xvfb96.log 2>&1 &
XV=$!
sleep 1
DISPLAY=$DISP $ENGINE 联机主程序.ls >"$LOG" 2>&1 &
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
if [ -z "$WID" ]; then echo "FAIL：没有找到六书联机窗口"; tail -20 "$LOG"; exit 1; fi
echo "联机窗口已出现：$WID"

# 等待脚本完成登录并下发初始区块
for i in $(seq 1 80); do
  grep -q '已进入原版 26.1.2 服务端' "$LOG" && break
  sleep 0.5
done
if ! grep -q '已进入原版 26.1.2 服务端' "$LOG"; then echo "FAIL：未完成进服"; tail -25 "$LOG"; exit 1; fi
sleep 2.0
xdotool windowfocus "$WID"
sleep 0.8

BEFORE=$(python3 "$RCON" 'data get entity Liushu Pos')
echo "服务端侧移动前坐标：$BEFORE"

# 1. 出生点视角截图
xdotool key F2; sleep 2.6

# 2. 鼠标转视角 + W 前进 + 空格跳跃，再截图
xdotool mousemove_relative -- 240 -40; sleep 1.0
xdotool keydown w; sleep 1.2; xdotool keyup w
xdotool key space; sleep 0.45
xdotool key F2; sleep 2.6

AFTER=$(python3 "$RCON" 'data get entity Liushu Pos')
echo "服务端侧移动后坐标：$AFTER"

# 3. 连续前进 0.8 秒，验证服务端坐标继续变化
xdotool keydown w; sleep 0.8; xdotool keyup w; sleep 0.5
AFTER2=$(python3 "$RCON" 'data get entity Liushu Pos')
echo "服务端侧再次移动后坐标：$AFTER2"

# 4. F3 隐藏 HUD 后截干净场景，再恢复
xdotool key F3; sleep 1.2
xdotool key F2; sleep 2.8
xdotool key F3; sleep 0.8

# 5. 外部 X11 整屏截屏
import -window root "$OUT/M2.0_联机X11外部截屏.png"

# 6. Esc 退出
xdotool key Escape
for i in $(seq 1 24); do
  kill -0 $GP 2>/dev/null || break
  sleep 0.25
done
if kill -0 $GP 2>/dev/null; then echo "FAIL：按 Esc 后进程未退出"; kill $GP; exit 1; fi
wait $GP; CODE=$?

python3 - "$BEFORE" "$AFTER" "$AFTER2" <<'PY' || exit 1
import re, sys
def nums(s):
    m = re.search(r'\[([^\]]+)\]', s)
    return [float(x.replace('d','')) for x in m.group(1).split(',')] if m else []
a, b, c = nums(sys.argv[1]), nums(sys.argv[2]), nums(sys.argv[3])
print('坐标对比（服务端 RCON）：', a, '→', b, '→', c)
if len(a) != 3 or len(b) != 3 or len(c) != 3:
    print('FAIL：RCON 没拿到三轴坐标'); sys.exit(1)
if abs(a[0]-b[0]) + abs(a[2]-b[2]) < 0.3 and abs(a[0]-c[0]) + abs(a[2]-c[2]) < 0.3:
    print('FAIL：服务端玩家坐标没有随按键变化'); sys.exit(1)
print('PASS：六书客户端发送的位置包已被原版服务端接受并改变玩家坐标')
PY

echo "进程退出码：$CODE"
echo '--- 六书联机客户端日志 ---'
grep -E '联机客户端启动|进服中|已进入原版|玩家出生点|已向服务端发送|联机截图已保存|联机运行中|联机客户端正常结束' "$LOG" | cut -c1-260
echo '--- 官方服务端日志（本次） ---'
tail -12 /tmp/liushu_official_server.log | cut -c1-220
echo '--- 产物 ---'
ls -lh "$OUT"/联机实机_*.png "$OUT"/M2.0_*.png 2>/dev/null
echo "验收日志：$LOG"
