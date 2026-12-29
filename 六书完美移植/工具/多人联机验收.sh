#!/bin/bash
# 六书 2.0 · M2.2 多人在线实机验收：
# 官方 26.1.2 服务端 + 两个六书客户端（Liushu 主视角 1280×720、Mujiang 队友 640×360）。
# 验证：玩家列表两人、远端玩家实体生成、官方默认皮肤立体模型、头顶名字标签、
#       队友移动同步、系统聊天与玩家进出提示。
set -u
cd "$(dirname "$0")/../游戏" || exit 1
ENGINE=../引擎/六书2/bin/六书_linux
RCON="../工具/rcon_query.py"
LOG="../验收/M2.2_多人联机验收日志.txt"
BOTLOG="../验收/M2.2_多人队友端日志.txt"
OUT=渲染输出
mkdir -p ../验收 "$OUT"
rm -f "$OUT"/多人_*.png "$LOG" "$BOTLOG"

if ! python3 "$RCON" list >/tmp/liushu_rcon_probe.txt 2>&1; then
  echo "FAIL：官方 26.1.2 服务端未运行"; exit 1
fi

cleanup() {
  for f in /tmp/m2_main.pid /tmp/m2_bot.pid /tmp/m2_xvfb_main.pid /tmp/m2_xvfb_bot.pid; do
    [ -f "$f" ] && kill "$(cat "$f")" 2>/dev/null
  done
  rm -f /tmp/m2_main.pid /tmp/m2_bot.pid /tmp/m2_xvfb_main.pid /tmp/m2_xvfb_bot.pid
}
trap cleanup EXIT

# 清理上次测试可能残留的 Xvfb :88 / :89
for d in ":88" ":89"; do
  pids=$(pgrep -f "Xvfb $d " || true)
  [ -n "$pids" ] && kill $pids 2>/dev/null || true
done
sleep 0.5

# 清空测试点上方草木，保证队友模型无遮挡（保留 y=75 地面）
python3 "$RCON" 'fill 0 76 0 5 80 7 minecraft:air' >/dev/null 2>&1 || true

Xvfb :88 -screen 0 1280x720x24 -nolisten tcp >/tmp/m2_xvfb88.log 2>&1 &
echo $! > /tmp/m2_xvfb_main.pid
Xvfb :89 -screen 0 640x360x24 -nolisten tcp >/tmp/m2_xvfb89.log 2>&1 &
echo $! > /tmp/m2_xvfb_bot.pid
sleep 1

# 1. 启动主客户端
DISPLAY=:88 $ENGINE 多人实机.ls >"$LOG" 2>&1 &
echo $! > /tmp/m2_main.pid
MAINPID=$(cat /tmp/m2_main.pid)

for i in $(seq 1 160); do
  grep -q '主客户端已进服' "$LOG" && break
  kill -0 "$MAINPID" 2>/dev/null || { echo "FAIL：主客户端提前退出"; tail -30 "$LOG"; exit 1; }
  sleep 0.2
done
if ! grep -q '主客户端已进服' "$LOG"; then echo "FAIL：主客户端未进服"; tail -30 "$LOG"; exit 1; fi
echo "主客户端已进服：$(grep '主客户端已进服' "$LOG" | head -1 | cut -c1-200)"

# 主客户端切创造并定位到出生点 (1.5,76,1.5)，面向 +Z
python3 "$RCON" 'gamemode creative Liushu' >/dev/null
TP=$(python3 "$RCON" 'tp Liushu 1.5 76 1.5 0 -10')
echo "主客户端传送：$TP"

# 2. 启动队友端，等其进服后定位到 (1.5,76,4.5)，面向 -Z 与主客户端对视
DISPLAY=:89 $ENGINE 多人队友.ls >"$BOTLOG" 2>&1 &
echo $! > /tmp/m2_bot.pid
BOTPID=$(cat /tmp/m2_bot.pid)
for i in $(seq 1 160); do
  grep -q '队友端已进服' "$BOTLOG" && break
  kill -0 "$BOTPID" 2>/dev/null || { echo "FAIL：队友端提前退出"; tail -30 "$BOTLOG"; exit 1; }
  sleep 0.2
done
if ! grep -q '队友端已进服' "$BOTLOG"; then echo "FAIL：队友端未进服"; tail -30 "$BOTLOG"; exit 1; fi
echo "队友端已进服：$(grep '队友端已进服' "$BOTLOG" | head -1 | cut -c1-200)"
python3 "$RCON" 'gamemode creative Mujiang' >/dev/null
TP2=$(python3 "$RCON" 'tp Mujiang 1.5 76 4.5 180 0')
echo "队友端传送：$TP2"
sleep 0.4
LIST=$(python3 "$RCON" 'list')
echo "RCON list：$LIST"

# 3. 等主客户端自然退出（最多 45 秒）
for i in $(seq 1 225); do
  kill -0 "$MAINPID" 2>/dev/null || break
  sleep 0.2
done
if kill -0 "$MAINPID" 2>/dev/null; then
  echo "FAIL：主客户端未在 45 秒内完成"
  kill "$MAINPID" 2>/dev/null
  tail -40 "$LOG"
  exit 1
fi
wait "$MAINPID" 2>/dev/null
CODE=$?
echo "主客户端退出码：$CODE"

# 4. 核对截图与客户端日志
for f in "$OUT/多人_1_看到队友.png" "$OUT/多人_2_队友移动.png" "$OUT/多人_3_聊天与玩家列表.png"; do
  if [ ! -s "$f" ]; then echo "FAIL：缺少截图 $f"; exit 1; fi
  echo "截图存在：$f ($(stat -c%s "$f") 字节)"
done

PASS=1
grep -q '看到队友：真' "$LOG" || { echo "FAIL：未看到队友"; PASS=0; }
grep -q '移动同步结果：真' "$LOG" || { echo "FAIL：移动同步失败"; PASS=0; }
grep -q '聊天同步结果：真' "$LOG" || { echo "FAIL：聊天同步失败"; PASS=0; }
grep -q '“Liushu”, “Mujiang”' "$LOG" || { echo "FAIL：玩家列表未包含两人"; PASS=0; }
grep -q '移动同步结果：真' "$LOG" && grep -q '聊天同步结果：真' "$LOG" || PASS=0

echo '--- 六书主客户端关键日志 ---'
grep -E '多人主客户端启动|主客户端已进服|远端玩家生成等待|看到队友|已截图|移动同步结果|聊天同步结果|验证结果|多人主客户端结束' "$LOG" | cut -c1-260
echo '--- 六书队友端关键日志 ---'
grep -E '队友端启动|队友端已进服|已发送|队友端结束' "$BOTLOG" | cut -c1-220
echo '--- 服务端日志（聊天与进出） ---'
grep -E '<Mujiang>|Mujiang joined|Mujiang left|Liushu joined|Liushu left' /tmp/liushu_official_server.log | tail -12 | cut -c1-200

if [ "$PASS" = "1" ]; then
  echo "M2.2 多人在线验收：PASS"
  exit 0
else
  echo "M2.2 多人在线验收：FAIL"
  exit 1
fi