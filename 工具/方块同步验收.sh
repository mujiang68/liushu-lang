#!/bin/bash
# 六书 2.0 · M2.1 原版方块交互同步实机验收：
# 在 Xvfb 里启动「联机方块同步.ls」，直连官方 26.1.2 服务端（协议 775）。
# 服务端侧用 RCON 切创造模式，再用 RCON 独立核验：
#   客户端发包放置石头 → 服务端世界里 (2,76,2) 真的是 minecraft:stone；
#   客户端发包挖掉石头 → 服务端世界里 (2,76,2) 真的是 minecraft:air；
# 同时检查六书客户端经服务端 block_update 刷新后的本地世界与截图。
set -u
cd "$(dirname "$0")/../游戏" || exit 1
ENGINE=../引擎/六书2/bin/六书_linux
DISP=:95
OUT=渲染输出
LOG=../验收/M2.1_方块同步验收日志.txt
RCON=../工具/rcon_query.py
mkdir -p ../验收 "$OUT"
rm -f "$OUT"/方块同步_*.png "$LOG"

if ! python3 "$RCON" list >/tmp/liushu_rcon_probe.txt 2>&1; then
  echo "FAIL：官方 26.1.2 服务端未运行"; exit 1
fi

Xvfb $DISP -screen 0 1280x720x24 -nolisten tcp >/tmp/liushu_xvfb95.log 2>&1 &
XV=$!
sleep 1
DISPLAY=$DISP $ENGINE 联机方块同步.ls >"$LOG" 2>&1 &
GP=$!
cleanup() { kill $GP 2>/dev/null; kill $XV 2>/dev/null; wait $GP 2>/dev/null; wait $XV 2>/dev/null; }
trap cleanup EXIT

# 1. 等待客户端进服
for i in $(seq 1 120); do
  grep -q '已进服：' "$LOG" && break
  kill -0 $GP 2>/dev/null || { echo "FAIL：客户端进程提前退出"; tail -25 "$LOG"; exit 1; }
  sleep 0.25
done
if ! grep -q '已进服：' "$LOG"; then echo "FAIL：未完成进服"; tail -25 "$LOG"; exit 1; fi
echo "客户端已进服：$(grep '已进服：' "$LOG" | head -1 | cut -c1-200)"

# 2. 确认玩家在线后，服务端侧切创造模式并传送到测试位置（客户端脚本会等模式变 1 再留 2 秒）
ONLINE=""
for i in $(seq 1 30); do
  ONLINE=$(python3 "$RCON" 'list')
  echo "$ONLINE" | grep -q 'Liushu' && break
  sleep 0.1
done
echo "RCON list：$ONLINE"
GM=$(python3 "$RCON" 'gamemode creative Liushu' 2>&1)
TP=$(python3 "$RCON" 'tp Liushu 1.5 76 1.5 45 -21' 2>&1)
GAMETYPE=$(python3 "$RCON" 'data get entity Liushu playerGameType' 2>&1)
POSNOW=$(python3 "$RCON" 'data get entity Liushu Pos' 2>&1)
echo "RCON 切创造返回：[$GM] · 传送返回：[$TP]"
echo "服务端侧游戏模式：$GAMETYPE"
echo "服务端侧传送后坐标：$POSNOW"

# 3. 等客户端算出放置位置，解析放置纵坐标
for i in $(seq 1 80); do
  grep -q '放置位置 (2,' "$LOG" && break
  kill -0 $GP 2>/dev/null || { echo "FAIL：客户端提前退出"; tail -30 "$LOG"; exit 1; }
  sleep 0.1
done
TARGET_Y=$(grep -oP '放置位置 \(2,\K-?[0-9]+' "$LOG" | head -1)
if [ -z "$TARGET_Y" ]; then echo "FAIL：没解析到放置纵坐标"; tail -30 "$LOG"; exit 1; fi
echo "放置目标坐标：2,$TARGET_Y,2"

# 3. 等客户端说「等待服务端核验放置」，此时用 RCON 查询方块
for i in $(seq 1 240); do
  grep -q '等待服务端核验放置' "$LOG" && break
  kill -0 $GP 2>/dev/null || { echo "FAIL：放置前进程退出"; tail -30 "$LOG"; exit 1; }
  sleep 0.1
done
if ! grep -q '等待服务端核验放置' "$LOG"; then echo "FAIL：未到达放置核验点"; tail -30 "$LOG"; exit 1; fi
PLACED=$(python3 "$RCON" "execute if block 2 $TARGET_Y 2 minecraft:stone")
POSPLACE=$(python3 "$RCON" 'data get entity Liushu Pos')
echo "服务端侧放置核验（execute if block 2 $TARGET_Y 2 minecraft:stone）：$PLACED · $POSPLACE"

# 4. 等客户端说「等待服务端核验挖除」，再用 RCON 查询方块
for i in $(seq 1 240); do
  grep -q '等待服务端核验挖除' "$LOG" && break
  kill -0 $GP 2>/dev/null || { echo "FAIL：挖除前进程退出"; tail -30 "$LOG"; exit 1; }
  sleep 0.1
done
if ! grep -q '等待服务端核验挖除' "$LOG"; then echo "FAIL：未到达挖除核验点"; tail -30 "$LOG"; exit 1; fi
MINED=$(python3 "$RCON" "execute if block 2 $TARGET_Y 2 minecraft:air")
echo "服务端侧挖除核验（execute if block 2 $TARGET_Y 2 minecraft:air）：$MINED"

# 5. 等客户端自然退出
for i in $(seq 1 120); do
  kill -0 $GP 2>/dev/null || break
  sleep 0.1
done
if kill -0 $GP 2>/dev/null; then echo "FAIL：客户端未自动退出"; kill $GP; exit 1; fi
wait $GP; CODE=$?

# 6. 汇总
echo "进程退出码：$CODE"
echo '--- 六书客户端日志 ---'
grep -E '方块同步验收启动|已进服|当前游戏模式|承托方块|放置位置|放置前|放置后方块=|挖除后方块=|验证结果|方块同步验收结束|服务端方块更新' "$LOG" | cut -c1-260
echo '--- 官方服务端日志（本次尾巴） ---'
tail -10 /tmp/liushu_official_server.log | cut -c1-220
echo '--- 产物 ---'
ls -lh "$OUT"/方块同步_*.png 2>/dev/null

FAIL=0
echo "$PLACED" | grep -q 'Test passed' || { echo 'FAIL：服务端侧没有看到石头'; FAIL=1; }
echo "$MINED" | grep -q 'Test passed' || { echo 'FAIL：服务端侧石头没有被挖掉'; FAIL=1; }
grep -q '放置后方块=石头' "$LOG" || { echo 'FAIL：客户端服务端更新后没变成石头'; FAIL=1; }
grep -q '挖除后方块=空气' "$LOG" || { echo 'FAIL：客户端服务端更新后没变回空气'; FAIL=1; }
grep -q '放置成功=真' "$LOG" || { echo 'FAIL：放置成功标志不是真'; FAIL=1; }
grep -q '挖除成功=真' "$LOG" || { echo 'FAIL：挖除成功标志不是真'; FAIL=1; }
[ $FAIL -eq 0 ] && echo 'PASS：M2.1 方块交互经原版 26.1.2 服务端双向同步验收通过'
exit $FAIL