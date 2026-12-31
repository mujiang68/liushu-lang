#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""把公开仓库文档里的内部环境称呼替换为中性词，并提交回 main。"""
import os, subprocess, sys
from pathlib import Path

ROOT = Path(os.environ.get("GITHUB_WORKSPACE", Path(__file__).resolve().parent.parent.parent))
TOKEN = os.environ.get("GH_TOKEN", "")

REPLACEMENTS = [
    ("云电脑移植试验", "Linux 无窗口移植试验"),
    ("云电脑记忆", "本地记忆"),
    ("云电脑本地记忆", "本地记忆"),
    ("云电脑 EGL", "Linux EGL"),
    ("云电脑上用 xvfb-run", "无显示服务器上用 xvfb-run"),
    ("云电脑自动化用 xvfb-run", "无显示环境用 xvfb-run"),
    ("云电脑用 xvfb-run", "无显示环境用 xvfb-run"),
    ("云电脑", "开发环境"),
]
EXTS = {".md", ".txt", ".go", ".ls", ".sh", ".py", ".yml", ".yaml", ".json", ".html", ".css", ".js"}


def git(*args, **kw):
    return subprocess.run(["git", *args], cwd=ROOT, check=True, **kw)


def main():
    changed = []
    raw = subprocess.run(["git", "ls-files", "-z"], cwd=ROOT, check=True,
                         capture_output=True).stdout
    files = [x.decode("utf-8", "surrogateescape") for x in raw.split(b"\0") if x]
    for rel in files:
        if rel == "工作区/历史发行/cleanup_public_wording.py" or rel.startswith(".github/workflows/"):
            continue
        p = ROOT / rel
        if p.suffix.lower() not in EXTS or not p.is_file():
            continue
        try:
            s = p.read_text(encoding="utf-8")
        except UnicodeDecodeError:
            continue
        if "云电脑" not in s:
            continue
        new = s
        for a, b in REPLACEMENTS:
            new = new.replace(a, b)
        if new != s:
            p.write_text(new, encoding="utf-8")
            changed.append(rel)
    if not changed:
        print("公开文档中没有需要替换的称呼")
        return 0
    print("替换公开称呼的文件数：", len(changed))
    for rel in changed:
        print(" -", rel)
    git("config", "user.name", "github-actions[bot]")
    git("config", "user.email", "41898282+github-actions[bot]@users.noreply.github.com")
    git("add", "-A")
    git("commit", "-q", "-m", "文档：公开仓库统一使用中性环境表述")
    if not TOKEN:
        raise RuntimeError("缺少 GH_TOKEN")
    remote = f"https://x-access-token:{TOKEN}@github.com/{os.environ.get('GITHUB_REPOSITORY', 'mujiang68/liushu-lang')}.git"
    subprocess.run(["git", "push", "-q", remote, "HEAD:main"], cwd=ROOT, check=True)
    print("已推送文档措辞整理提交")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
