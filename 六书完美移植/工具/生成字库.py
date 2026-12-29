#!/usr/bin/env python3
# 六书 2.0 HUD 字库生成器：把界面可能用到的汉字与半角字符烘焙成 18×18 灰度位图。
# 字体：Noto Sans CJK SC（思源黑体，开源 OFL），不把字体文件本身打进可执行程序。
import json, struct, sys, os
from PIL import Image, ImageDraw, ImageFont

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
FONT = "/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc"
CELL = 18
BASELINE = 15

UI = (
    "六书 我的世界 移植 实机 可玩 原型 帧率 坐标 位置 方块 选中 物品栏 操作 提示 "
    "移动 跳跃 视角 左键 挖掉 右键 放置 切换 截图 退出 保存 已 成功 失败 欢迎 "
    "按 键 鼠标 控制 空格 左键挖 右键放 数字 选 方块名 当前 朝向 东 南 西 北 "
    "草方块 泥土 石头 圆石 云杉原木 云杉木板 玻璃 火把 工作台 空气 水 秒 米 "
    "坐标轴 深度 高度 横 纵 深 第 次 生成 世界 官方 资源 加载 完成 正在 就绪 "
    "记录 截图成功 退出游戏 请 稍候 没有 无法 错误 提示信息 准星 瞄准 距离 "
    "生命 饥饿 经验 等级 物品 名称 数量 速度 行走 奔跑 飞行 潜行 创造 生存 "
    "白天 夜晚 天气 晴朗 森林 河流 沙滩 山地 洞穴 高原 平原 针叶林 "
    "WASD 移动 · 空格 跳跃 · 鼠标 视角 · 左键 挖掉 · 右键 放置 · 1-9 选方块 · F2 截图 · Esc 退出"
    "Q 切换 物品栏 显示 隐藏 调试 信息 渲染 面数 区块 视角 参数 "
    "甲 乙 丙 丁 戊 己 庚 辛 壬 癸 子 丑 寅 卯 辰 巳 午 未 申 酉 戌 亥 "
    "一二三四五六七八九十百千万亿零两"
    "，。！？：；、（）【】《》「」『』“”‘’—…·～　"
)

def collect():
    chars = set(chr(c) for c in range(0x20, 0x7f))
    chars |= set(UI)
    lang = os.path.join(ROOT, "官方资源", "语言_zh_cn.json")
    if os.path.exists(lang):
        data = json.load(open(lang, encoding="utf-8"))
        for k, v in data.items():
            chars |= set(str(v))
    chars.discard("\n"); chars.discard("\r"); chars.discard("\t")
    # 只保留基本多文种平面内可打印的字符
    chars = {c for c in chars if 0x20 <= ord(c) <= 0xFFFF and not (0xD800 <= ord(c) <= 0xDFFF)}
    return sorted(chars, key=ord)

def main():
    font = ImageFont.truetype(FONT, 16, index=2)
    chars = collect()
    out = bytearray()
    out += b"LSHUFONT" + struct.pack("<IIII", 1, len(chars), CELL, CELL)
    for ch in chars:
        im = Image.new("L", (CELL, CELL), 0)
        d = ImageDraw.Draw(im)
        try:
            d.text((0, BASELINE), ch, font=font, fill=255, anchor="ls")
        except Exception:
            d.text((0, 2), ch, font=font, fill=255)
        adv = int(round(font.getlength(ch)))
        if adv < 1: adv = 1
        if adv > 32: adv = 32
        out += struct.pack("<IB", ord(ch), adv) + im.tobytes()
    dst = os.path.join(ROOT, "引擎", "六书2", "字库.bin")
    with open(dst, "wb") as f:
        f.write(out)
    print("字库生成：%d 字，%d 字节 -> %s" % (len(chars), len(out), dst))
    # 样张
    sample = Image.new("RGB", (640, 110), (24, 28, 34))
    sd = ImageDraw.Draw(sample)
    sd.text((10, 8), "六书 2.0 · 我的世界 26.1.2 可玩原型", font=font, fill=(255, 255, 255))
    sd.text((10, 34), "选中：云杉木板  坐标 (12, 77, 9)  60 帧/秒", font=font, fill=(255, 255, 255))
    sd.text((10, 60), "WASD 移动 · 空格 跳跃 · 左键 挖掉 · 右键 放置 · F2 截图", font=font, fill=(230, 230, 230))
    sd.text((10, 86), "草方块 泥土 石头 圆石 云杉原木 玻璃 火把 工作台 箱子", font=font, fill=(180, 220, 255))
    os.makedirs(os.path.join(ROOT, "游戏", "渲染输出"), exist_ok=True)
    sample.save(os.path.join(ROOT, "游戏", "渲染输出", "字库样张.png"))

if __name__ == "__main__":
    main()
