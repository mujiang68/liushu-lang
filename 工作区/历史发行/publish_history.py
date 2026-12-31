#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""补发六书 2.0 ~ 2.13 历史 GitHub Releases（GitHub Actions 执行，幂等）。"""
import os, shutil, subprocess, sys, tempfile, time
from pathlib import Path

REPO = os.environ.get("GITHUB_REPOSITORY", "mujiang68/liushu-lang")
TOKEN = os.environ.get("GH_TOKEN", "")
WORKDIR = Path(__file__).resolve().parent
ROOT = Path(os.environ.get("GITHUB_WORKSPACE", WORKDIR.parent.parent))
DIST = Path(os.environ.get("RUNNER_TEMP", "/tmp")) / "liushu-history-dist"

# tag, version, title, target (SHA / None 表示由源码快照生成归档提交), [(asset名, CDN URL)]
RELEASES = [
    ("v2.0.0", "2.0.0", "六书 2.0（2.0.0 · 我的世界完美移植 M1~M2.1）", None, [
        ("liushu-2.0.0-source.zip", "https://aka.doubaocdn.com/s/UA1AKAMven")]),
    ("v2.1.0", "2.1.0", "六书 2.1（2.1.0 · 继承/闭包/原生编译起步）", None, [
        ("liushu-2.1.0-source.zip", "https://aka.doubaocdn.com/s/KJ69u4BCKS")]),
    ("v2.2.0", "2.2.0", "六书 2.2（2.2.0 · 接口/匹配/原生异常/数值特化）", None, [
        ("liushu-2.2.0-source.zip", "https://aka.doubaocdn.com/s/PckqRdQb3E")]),
    ("v2.2.1", "2.2.1", "六书 2.2.1（2.2.1 · 边界打磨与随机差分）", None, [
        ("liushu-2.2.1-source.zip", "https://aka.doubaocdn.com/s/QD8laRO5kH")]),
    ("v2.3.0", "2.3.0", "六书 2.3（2.3.0 · 常量与解构）", None, [
        ("liushu-2.3.0-source.zip", "https://aka.doubaocdn.com/s/rbBHDxDLs1")]),
    ("v2.4.0", "2.4.0", "六书 2.4（2.4.0 · 运算符重载）", None, [
        ("liushu-2.4.0-source.zip", "https://aka.doubaocdn.com/s/9AKYxxUVkH")]),
    ("v2.5.0", "2.5.0", "六书 2.5（2.5.0 · 扩展体系/模块/外部扩展协议）", None, [
        ("liushu-2.5.0-source.zip", "https://aka.doubaocdn.com/s/uzxchKWGcN")]),
    ("v2.6.0", "2.6.0", "六书 2.6（2.6.0 · 可读性革命/包管理）",
     "80825024926853331bd08aa9379af464ec589ff3", [
        ("liushu-2.6.0-source.zip", "https://aka.doubaocdn.com/s/d8mqN61ioa")]),
    ("v2.7.0", "2.7.0", "六书 2.7（2.7.0 · 原生性能冲刺）",
     "8ba26251828ce25a8c1f49ad92147c3fe0052346", [
        ("liushu-2.7.0-source.zip", "https://aka.doubaocdn.com/s/jxbOtrsU1B")]),
    ("v2.8.0", "2.8.0", "六书 2.8（2.8.0 · 对象/集合/模块 AOT 综合速度）",
     "e596221290b64626a4ffd809390ed0fff4d55626", [
        ("liushu-2.8.0-source.zip", "https://aka.doubaocdn.com/s/kfG9vt7aUw")]),
    ("v2.9.0", "2.9.0", "六书 2.9（2.9.0 · 底层多线程）",
     "09b5a99df1df02a105f6ea7f280b5976efc1a9b3", [
        ("liushu-2.9.0-source.zip", "https://aka.doubaocdn.com/s/fcRegCQoNP")]),
    ("v2.10.0", "2.10.0", "六书 2.10（2.10.0 · 逻辑核可扩展多线程）",
     "4a3edc8d46912413135978e3c18355a196dfa30e", [
        ("liushu-2.10.0-source.zip", "https://aka.doubaocdn.com/s/fUTtLjbK0F")]),
    ("v2.11.0", "2.11.0", "六书 2.11（2.11.0 · Windows/Linux/macOS 跨平台原生编译）",
     "7b36682ef861832137a158b650e39e96dd3e1e64", [
        ("liushu-2.11.0-source.zip", "https://aka.doubaocdn.com/s/3mDJolemV6")]),
    ("v2.12.0", "2.12.0", "六书 2.12（2.12.0 · 底层能力与 Win32 FFI）",
     "c1fbe6a96955cebe63d9a09b693252f320abf16b", [
        ("liushu-2.12.0-source.zip", "https://aka.doubaocdn.com/s/KinOcGBVdk"),
        ("liushu-2.12.0-windows-x64-arm64.zip", "https://aka.doubaocdn.com/s/wN1NOd8xDL")]),
    ("v2.13.0", "2.13.0", "六书 2.13（2.13.0 · 自然对齐结构体/内存块/Win32 扩展）",
     "7bd130389d6a56ca502679a7e5fec2644aaedf4a", [
        ("liushu-2.13.0-source.zip", "https://aka.doubaocdn.com/s/mtMX2XFjTr"),
        ("liushu-2.13.0-windows-x64-arm64.zip", "https://aka.doubaocdn.com/s/XROSZ1SJ5I")]),
]


def safe(cmd):
    out = " ".join(str(c) for c in cmd)
    return out.replace(TOKEN, "***") if TOKEN else out


def run(cmd, **kw):
    print("+", safe(cmd), flush=True)
    return subprocess.run(cmd, check=True, **kw)


def fetch(url, dest):
    if dest.exists() and dest.stat().st_size > 0:
        return
    dest.parent.mkdir(parents=True, exist_ok=True)
    print("下载", dest.name, "…", flush=True)
    tmp = dest.with_suffix(dest.suffix + ".part")
    last = None
    for attempt in range(1, 31):
        if tmp.exists():
            tmp.unlink()
        try:
            u = f"{url}?r={attempt}&t={int(time.time())}"
            subprocess.run([
                "curl", "-4", "--http1.1", "-L", "--fail", "--silent", "--show-error",
                "--connect-timeout", "15", "--max-time", "90",
                "--speed-limit", "1024", "--speed-time", "20",
                "-A", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36",
                "-o", str(tmp), u,
            ], check=True)
            if not tmp.exists() or tmp.stat().st_size == 0:
                raise RuntimeError("下载结果为空")
            subprocess.run(["unzip", "-tq", str(tmp)], check=True,
                           stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            tmp.replace(dest)
            print(f"  {dest.name}: {dest.stat().st_size:,} 字节，zip 校验通过（第 {attempt} 次尝试）", flush=True)
            return
        except Exception as e:
            last = e
            print(f"  第 {attempt} 次下载失败：{e}", flush=True)
            time.sleep(min(attempt, 5))
    raise RuntimeError(f"下载失败（重试 30 次）：{dest.name}：{last}")


def tag_exists(tag):
    return subprocess.run(["git", "rev-parse", "-q", "--verify", f"refs/tags/{tag}"],
                          cwd=ROOT, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode == 0


def release_exists(tag):
    return subprocess.run(["gh", "release", "view", tag], cwd=ROOT,
                          stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode == 0


def archive_tag(tag, version, source_zip):
    if tag_exists(tag):
        print(f"标签 {tag} 已存在，跳过归档提交创建")
        return
    print(f"为 {tag} 创建历史归档标签 …", flush=True)
    with tempfile.TemporaryDirectory(prefix="liushu-archive-") as td:
        t = Path(td)
        run(["unzip", "-q", str(source_zip), "-d", td])
        run(["git", "init", "-q"], cwd=t)
        run(["git", "config", "user.name", "github-actions[bot]"], cwd=t)
        run(["git", "config", "user.email", "41898282+github-actions[bot]@users.noreply.github.com"], cwd=t)
        run(["git", "add", "-A"], cwd=t)
        run(["git", "commit", "-q", "-m", f"六书 {version} 历史源码快照（归档标签）"], cwd=t)
        if not TOKEN:
            raise RuntimeError("缺少 GH_TOKEN")
        remote = f"https://x-access-token:{TOKEN}@github.com/{REPO}.git"
        subprocess.run(["git", "push", "-q", remote, f"HEAD:refs/tags/{tag}"], cwd=t, check=True)


def ensure_release(tag, version, title, target, assets):
    notes = WORKDIR / f"RELEASE_NOTES_{version}.md"
    if release_exists(tag):
        run(["gh", "release", "edit", tag, "--title", title, "--notes-file", str(notes)], cwd=ROOT)
        run(["gh", "release", "upload", tag, *[str(p) for p in assets], "--clobber"], cwd=ROOT)
        return
    cmd = ["gh", "release", "create", tag, *[str(p) for p in assets],
           "--title", title, "--notes-file", str(notes)]
    if not tag_exists(tag):
        if not target:
            raise RuntimeError(f"{tag} 标签不存在且没有目标提交")
        cmd += ["--target", target]
    run(cmd, cwd=ROOT)


def main():
    if not TOKEN:
        print("错误：未设置 GH_TOKEN", file=sys.stderr)
        return 1
    if DIST.exists():
        shutil.rmtree(DIST)
    DIST.mkdir(parents=True, exist_ok=True)
    paths = {}
    for _tag, version, _title, _target, assets in RELEASES:
        for name, url in assets:
            p = DIST / name
            fetch(url, p)
            paths[(version, name)] = p
    for tag, version, title, target, assets in RELEASES:
        asset_paths = [paths[(version, name)] for name, _ in assets]
        if target is None:
            archive_tag(tag, version, paths[(version, f"liushu-{version}-source.zip")])
        ensure_release(tag, version, title, target, asset_paths)
        print(f"完成 {tag}（{len(asset_paths)} 个资产）", flush=True)
    run(["gh", "release", "list", "--limit", "30"], cwd=ROOT)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
