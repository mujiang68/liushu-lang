#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""补发六书 2.0 ~ 2.13 历史 GitHub Releases（由 GitHub Actions 执行）。

- 资产：对应的源码快照 zip；2.12/2.13 额外附当时的 Windows x64/ARM64 发布包。
- 标签：2.6 ~ 2.13 指向当时的仓库提交；2.0 ~ 2.5 仓库尚无对应提交，
  由对应源码快照生成孤儿归档提交并打标签。
- 幂等：已存在的 Release 只更新标题、说明与资产，不删除 Release。
- 不在仓库或日志中写入任何凭据；使用 Actions 自动注入的 GH_TOKEN。
"""
import os
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

REPO = os.environ.get("GITHUB_REPOSITORY", "mujiang68/liushu-lang")
TOKEN = os.environ.get("GH_TOKEN", "")
WORKDIR = Path(__file__).resolve().parent
ROOT = Path(os.environ.get("GITHUB_WORKSPACE", WORKDIR.parent.parent))
DIST = Path(os.environ.get("RUNNER_TEMP", "/tmp")) / "liushu-history-dist"

# tag, version, title, target（历史提交 SHA / None 表示由源码快照生成归档提交）, assets[(ASCII 文件名, CDN URL)]
RELEASES = [
    ("v2.0.0", "2.0.0", "六书 2.0（2.0.0 · 我的世界完美移植 M1~M2.1）", None, [
        ("liushu-2.0.0-source.zip", "https://aka.doubaocdn.com/s/UA1AKAMven"),
    ]),
    ("v2.1.0", "2.1.0", "六书 2.1（2.1.0 · 继承/闭包/原生编译起步）", None, [
        ("liushu-2.1.0-source.zip", "https://aka.doubaocdn.com/s/KJ69u4BCKS"),
    ]),
    ("v2.2.0", "2.2.0", "六书 2.2（2.2.0 · 接口/匹配/原生异常/数值特化）", None, [
        ("liushu-2.2.0-source.zip", "https://aka.doubaocdn.com/s/PckqRdQb3E"),
    ]),
    ("v2.2.1", "2.2.1", "六书 2.2.1（2.2.1 · 边界打磨与随机差分）", None, [
        ("liushu-2.2.1-source.zip", "https://aka.doubaocdn.com/s/QD8laRO5kH"),
    ]),
    ("v2.3.0", "2.3.0", "六书 2.3（2.3.0 · 常量与解构）", None, [
        ("liushu-2.3.0-source.zip", "https://aka.doubaocdn.com/s/rbBHDxDLs1"),
    ]),
    ("v2.4.0", "2.4.0", "六书 2.4（2.4.0 · 运算符重载）", None, [
        ("liushu-2.4.0-source.zip", "https://aka.doubaocdn.com/s/9AKYxxUVkH"),
    ]),
    ("v2.5.0", "2.5.0", "六书 2.5（2.5.0 · 扩展体系/模块/外部扩展协议）", None, [
        ("liushu-2.5.0-source.zip", "https://aka.doubaocdn.com/s/uzxchKWGcN"),
    ]),
    ("v2.6.0", "2.6.0", "六书 2.6（2.6.0 · 可读性革命/包管理）",
     "80825024926853331bd08aa9379af464ec589ff3", [
        ("liushu-2.6.0-source.zip", "https://aka.doubaocdn.com/s/d8mqN61ioa"),
    ]),
    ("v2.7.0", "2.7.0", "六书 2.7（2.7.0 · 原生性能冲刺）",
     "8ba26251828ce25a8c1f49ad92147c3fe0052346", [
        ("liushu-2.7.0-source.zip", "https://aka.doubaocdn.com/s/jxbOtrsU1B"),
    ]),
    ("v2.8.0", "2.8.0", "六书 2.8（2.8.0 · 对象/集合/模块 AOT 综合速度）",
     "e596221290b64626a4ffd809390ed0fff4d55626", [
        ("liushu-2.8.0-source.zip", "https://aka.doubaocdn.com/s/kfG9vt7aUw"),
    ]),
    ("v2.9.0", "2.9.0", "六书 2.9（2.9.0 · 底层多线程）",
     "09b5a99df1df02a105f6ea7f280b5976efc1a9b3", [
        ("liushu-2.9.0-source.zip", "https://aka.doubaocdn.com/s/fcRegCQoNP"),
    ]),
    ("v2.10.0", "2.10.0", "六书 2.10（2.10.0 · 逻辑核可扩展多线程）",
     "4a3edc8d46912413135978e3c18355a196dfa30e", [
        ("liushu-2.10.0-source.zip", "https://aka.doubaocdn.com/s/fUTtLjbK0F"),
    ]),
    ("v2.11.0", "2.11.0", "六书 2.11（2.11.0 · Windows/Linux/macOS 跨平台原生编译）",
     "7b36682ef861832137a158b650e39e96dd3e1e64", [
        ("liushu-2.11.0-source.zip", "https://aka.doubaocdn.com/s/3mDJolemV6"),
    ]),
    ("v2.12.0", "2.12.0", "六书 2.12（2.12.0 · 底层能力与 Win32 FFI）",
     "c1fbe6a96955cebe63d9a09b693252f320abf16b", [
        ("liushu-2.12.0-source.zip", "https://aka.doubaocdn.com/s/KinOcGBVdk"),
        ("liushu-2.12.0-windows-x64-arm64.zip", "https://aka.doubaocdn.com/s/wN1NOd8xDL"),
    ]),
    ("v2.13.0", "2.13.0", "六书 2.13（2.13.0 · 自然对齐结构体/内存块/Win32 扩展）",
     "7bd130389d6a56ca502679a7e5fec2644aaedf4a", [
        ("liushu-2.13.0-source.zip", "https://aka.doubaocdn.com/s/mtMX2XFjTr"),
        ("liushu-2.13.0-windows-x64-arm64.zip", "https://aka.doubaocdn.com/s/XROSZ1SJ5I"),
    ]),
]


def _safe(cmd):
    out = " ".join(str(c) for c in cmd)
    if TOKEN:
        out = out.replace(TOKEN, "***")
    return out


def run(cmd, **kwargs):
    print("+", _safe(cmd), flush=True)
    return subprocess.run(cmd, check=True, **kwargs)


def fetch(url: str, dest: Path):
    if dest.exists() and dest.stat().st_size > 0:
        return
    dest.parent.mkdir(parents=True, exist_ok=True)
    print(f"下载 {dest.name} ...", flush=True)
    tmp = dest.with_suffix(dest.suffix + ".part")
    if tmp.exists():
        tmp.unlink()
    subprocess.run([
        "curl", "-L", "--fail", "--silent", "--show-error",
        "--retry", "3", "--retry-delay", "2", "--max-time", "600",
        "-o", str(tmp), url,
    ], check=True)
    tmp.replace(dest)
    # 校验 zip 完整性，避免 CDN 截断或错误页
    subprocess.run(["unzip", "-tq", str(dest)], check=True,
                   stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    print(f"  {dest.name}: {dest.stat().st_size:,} 字节（zip 校验通过）", flush=True)


def tag_exists(tag: str) -> bool:
    return subprocess.run(
        ["git", "rev-parse", "-q", "--verify", f"refs/tags/{tag}"],
        cwd=ROOT, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL
    ).returncode == 0


def release_exists(tag: str) -> bool:
    r = subprocess.run(["gh", "release", "view", tag], cwd=ROOT,
                       stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    return r.returncode == 0


def make_archive_tag(tag: str, version: str, source_zip: Path):
    """由旧源码快照生成孤儿归档提交并推送标签。"""
    if tag_exists(tag):
        print(f"标签 {tag} 已存在，跳过归档提交创建")
        return
    print(f"为 {tag} 从源码快照创建历史归档标签 ...", flush=True)
    with tempfile.TemporaryDirectory(prefix="liushu-archive-") as td:
        tdir = Path(td)
        run(["unzip", "-q", str(source_zip), "-d", str(tdir)])
        run(["git", "init", "-q"], cwd=tdir)
        run(["git", "config", "user.name", "github-actions[bot]"], cwd=tdir)
        run(["git", "config", "user.email", "41898282+github-actions[bot]@users.noreply.github.com"], cwd=tdir)
        run(["git", "add", "-A"], cwd=tdir)
        run(["git", "commit", "-q", "-m", f"六书 {version} 历史源码快照（归档标签）"], cwd=tdir)
        if not TOKEN:
            raise RuntimeError("缺少 GH_TOKEN")
        remote = f"https://x-access-token:{TOKEN}@github.com/{REPO}.git"
        subprocess.run(["git", "push", "-q", remote, f"HEAD:refs/tags/{tag}"],
                       cwd=tdir, check=True)


def ensure_release(tag, version, title, target, asset_paths):
    notes = WORKDIR / f"RELEASE_NOTES_{version}.md"
    if not notes.exists():
        raise FileNotFoundError(notes)
    if release_exists(tag):
        run(["gh", "release", "edit", tag, "--title", title, "--notes-file", str(notes)], cwd=ROOT)
        run(["gh", "release", "upload", tag, *[str(p) for p in asset_paths], "--clobber"], cwd=ROOT)
        return
    if tag_exists(tag):
        cmd = ["gh", "release", "create", tag, *[str(p) for p in asset_paths],
               "--title", title, "--notes-file", str(notes)]
    else:
        if not target:
            raise RuntimeError(f"{tag} 标签不存在且没有目标提交")
        cmd = ["gh", "release", "create", tag, *[str(p) for p in asset_paths],
               "--target", target, "--title", title, "--notes-file", str(notes)]
    run(cmd, cwd=ROOT)


def main():
    if not TOKEN:
        print("错误：未设置 GH_TOKEN", file=sys.stderr)
        return 1
    if DIST.exists():
        shutil.rmtree(DIST)
    DIST.mkdir(parents=True, exist_ok=True)

    # 先把所有资产下载到本地
    paths = {}
    for tag, version, _title, _target, assets in RELEASES:
        for name, url in assets:
            dest = DIST / name
            fetch(url, dest)
            paths[(version, name)] = dest

    # 2.0 ~ 2.5：从源码快照创建归档标签；2.6 起打已有历史提交标签
    for tag, version, title, target, assets in RELEASES:
        asset_paths = [paths[(version, name)] for name, _url in assets]
        if target is None:
            make_archive_tag(tag, version, paths[(version, f"liushu-{version}-source.zip")])
        ensure_release(tag, version, title, target, asset_paths)
        print(f"完成 {tag}（{len(asset_paths)} 个资产）", flush=True)

    run(["gh", "release", "list", "--limit", "30"], cwd=ROOT)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
