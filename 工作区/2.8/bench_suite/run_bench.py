#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
六书 2.7 性能冲刺 —— 多负载跨语言 benchmark runner（采集六书 2.6 基线）。

覆盖负载：sum_i / sum_f / fib / list_dict / object / module
每种语言：六书解释器 2.6、六书原生 2.6、Go、Rust、C++。
每个负载每个语言跑 ≥5 次，记录 min 与中位数；校验四语言（及六书解释器/原生）输出数值一致。

产物：
  results_2.6.json  机器可读结果（含每次运行耗时、校验值、stderr）
  results_2.6.md    Markdown 表格（min / 中位数，秒）

用法：
  python3 run_bench.py              # 全量编译 + 测速
  python3 run_bench.py --no-build   # 复用 bin/ 下已有编译产物
  BENCH_RUNS=7 python3 run_bench.py # 调整重复次数（默认 5）
"""
import os
import re
import sys
import json
import time
import shutil
import statistics
import subprocess
import datetime
import platform

ROOT = os.path.dirname(os.path.abspath(__file__))
BIN = os.path.join(ROOT, "bin")
SRC = os.path.join(ROOT, "src")
LS_VER = os.environ.get("LS_VER", "2.6")
LS_BIN = os.path.join(BIN, f"六书_linux_{LS_VER}")
# 引擎源码根（原生编译需按 cwd 候选 引擎/六书2 找到 eval.go 所在目录）
ENGINE_ROOT = "/home/user/Doubao/chats/38462235180429826/六书完美移植"
RUNS = int(os.environ.get("BENCH_RUNS", "5"))

WORKLOADS = ["sum_i", "sum_f", "fib", "list_dict", "object", "module"]
LS_ENTRY = {"module": "主.ls"}  # 模块负载的六书主文件

LANGS = ["liushu_interp", "liushu_native", "go", "rust", "cpp"]
LANG_LABEL = {
    "liushu_interp": f"六书解释器 {LS_VER}",
    "liushu_native": f"六书原生 {LS_VER}",
    "go": "Go",
    "rust": "Rust",
    "cpp": "C++",
}

# 预期校验值（用于正确性核对；来自六书解释器实测 + 独立解析）
EXPECTED = {
    "sum_i": 50000005000000,
    "sum_f": 5000000.0,
    "fib": 2178309,
    "list_dict": 7500100000,
    "object": 60000300000,
    "module": 41671041737500.0,
}

ENV = dict(os.environ)
ENV["PATH"] = os.path.expanduser("~/.cargo/bin") + ":" + ENV.get("PATH", "")


def ls_path(w):
    return os.path.join(SRC, w, LS_ENTRY.get(w, "main.ls"))


def go_sources(w):
    if w == "module":
        return [os.path.join(SRC, w, f) for f in ("main.go", "helpers_a.go", "helpers_b.go")]
    return [os.path.join(SRC, w, "main.go")]


def cpp_sources(w):
    if w == "module":
        return [os.path.join(SRC, w, f) for f in ("main.cpp", "helpers_a.cpp", "helpers_b.cpp")]
    return [os.path.join(SRC, w, "main.cpp")]


def build_commands(w):
    return {
        "go": ["go", "build", "-o", os.path.join(BIN, f"{w}_go")] + go_sources(w),
        "rust": ["rustc", "-O", "-o", os.path.join(BIN, f"{w}_rs"),
                 os.path.join(SRC, w, "main.rs")],
        "cpp": ["g++", "-O2", "-std=c++17", "-o", os.path.join(BIN, f"{w}_cpp")] + cpp_sources(w),
        "liushu_native": [LS_BIN, "--原生编译", ls_path(w),
                          os.path.join(BIN, f"{w}_ls_native")],
    }


def runner_cmd(w, lang):
    if lang == "liushu_interp":
        return [LS_BIN, ls_path(w)]
    if lang == "liushu_native":
        return [os.path.join(BIN, f"{w}_ls_native")]
    suffix = {"go": "_go", "rust": "_rs", "cpp": "_cpp"}[lang]
    return [os.path.join(BIN, f"{w}{suffix}")]


CHECK_RE = re.compile(r"check=([-+0-9.eE]+)")


def run_once(cmd):
    t0 = time.perf_counter()
    try:
        p = subprocess.run(cmd, capture_output=True, text=True, timeout=180,
                            cwd=ROOT, env=ENV)
        dt = time.perf_counter() - t0
        m = CHECK_RE.search(p.stdout or "")
        check = float(m.group(1)) if m else None
        return {
            "time_s": dt,
            "check": check,
            "exit": p.returncode,
            "stdout": (p.stdout or "").strip(),
            "stderr": (p.stderr or "").strip(),
        }
    except Exception as e:  # noqa: BLE001
        return {"time_s": None, "check": None, "exit": -1,
                "stdout": "", "stderr": repr(e)}


def rel_close(a, b, tol=1e-9):
    if a is None or b is None:
        return False
    return abs(a - b) <= tol * max(1.0, abs(a), abs(b))


def probe_versions():
    def run(cmd):
        try:
            p = subprocess.run(cmd, capture_output=True, text=True, env=ENV, timeout=30)
            return (p.stdout or p.stderr).strip().splitlines()[0]
        except Exception as e:  # noqa: BLE001
            return f"未知 ({e!r})"
    return {
        "go": run(["go", "version"]),
        "rustc": run(["rustc", "--version"]),
        "g++": run(["g++", "--version"]),
        "python": platform.python_version(),
        "platform": platform.platform(),
    }


def main():
    no_build = "--no-build" in sys.argv
    os.makedirs(BIN, exist_ok=True)
    results = {
        "meta": {
            "generated_at": datetime.datetime.now().isoformat(timespec="seconds"),
            "liushu": LS_VER,
            "runs": RUNS,
            "workloads": WORKLOADS,
            "toolchains": probe_versions(),
            "note": "耗时为整进程 wall-clock 秒；min 为多次运行最小值，median 为中位数。",
        },
        "workloads": {},
    }

    for w in WORKLOADS:
        entry = {"expected_check": EXPECTED[w], "runners": {}, "errors": []}
        print(f"\n=== {w} ===")

        # 1) 编译
        if not no_build:
            for lang, cmd in build_commands(w).items():
                # 六书原生编译需要引擎源码目录；cwd 切到引擎根以命中 引擎/六书2 候选
                build_cwd = ENGINE_ROOT if lang == "liushu_native" else ROOT
                t0 = time.perf_counter()
                p = subprocess.run(cmd, capture_output=True, text=True, env=ENV,
                                   cwd=build_cwd, timeout=300)
                dt = time.perf_counter() - t0
                if p.returncode != 0:
                    entry["errors"].append({
                        "stage": f"build:{lang}", "cmd": cmd,
                        "stderr": (p.stderr or "").strip(),
                    })
                    print(f"  [编译失败] {lang}: {(p.stderr or '').strip()[:200]}")
                else:
                    print(f"  编译 {lang} 完成 ({dt:.2f}s)")

        # 2) 测速
        for lang in LANGS:
            cmd = runner_cmd(w, lang)
            if not os.path.exists(cmd[0]):
                entry["runners"][lang] = {
                    "check": None, "min_s": None, "median_s": None,
                    "runs": [], "error": "产物不存在: " + cmd[0],
                }
                entry["errors"].append({"stage": f"run:{lang}", "error": "产物不存在"})
                continue
            runs = [run_once(cmd) for _ in range(RUNS)]
            ok_times = [r["time_s"] for r in runs if r["exit"] == 0 and r["time_s"] is not None]
            failed = [r for r in runs if r["exit"] != 0]
            entry["runners"][lang] = {
                "check": runs[0]["check"] if runs else None,
                "min_s": min(ok_times) if ok_times else None,
                "median_s": statistics.median(ok_times) if ok_times else None,
                "runs": [round(t, 9) for t in ok_times],
                "error": (failed[0]["stderr"][:300] if failed else None),
            }
            r = entry["runners"][lang]
            print(f"  {LANG_LABEL[lang]:<14} min={r['min_s']} median={r['median_s']} "
                  f"check={r['check']}")

        # 3) 一致性核对
        checks = [v["check"] for v in entry["runners"].values() if v["check"] is not None]
        consistent = len(checks) == len(LANGS) and all(
            rel_close(c, checks[0]) for c in checks[1:])
        entry["check_consistent"] = consistent
        if not consistent:
            entry["errors"].append({"stage": "checksum", "checks": checks})
        print(f"  校验一致: {consistent}  预期={EXPECTED[w]}")
        results["workloads"][w] = entry

    write_json(results)
    write_markdown(results)
    print(f"\n完成：results_{LS_VER}.json / results_{LS_VER}.md")


def write_json(results):
    out = os.path.join(ROOT, f"results_{LS_VER}.json")
    with open(out, "w", encoding="utf-8") as f:
        json.dump(results, f, ensure_ascii=False, indent=2)


def fmt(v):
    return "—" if v is None else f"{v:.6f}"


def write_markdown(results):
    lines = []
    lines.append(f"# 六书 {LS_VER} 跨语言性能（bench_suite）\n")
    lines.append(f"- 生成时间：{results['meta']['generated_at']}")
    lines.append(f"- 重复次数：{results['meta']['runs']}（取 min / 中位数）")
    lines.append(f"- 工具链：{results['meta']['toolchains']['go']}；"
                 f"{results['meta']['toolchains']['rustc']}；"
                 f"{results['meta']['toolchains']['g++']}")
    lines.append("- 耗时：整进程 wall-clock，单位秒；Go/Rust/C++ 均为 -O2/--release 优化。\n")

    ver = results["meta"].get("liushu", LS_VER)
    labels = {l: LANG_LABEL[l].replace("2.6", ver) for l in LANGS}
    header = "| 负载 | " + " | ".join(labels[l] for l in LANGS) + " | 校验值 | 一致 |"
    sep = "|" + "---|" * (len(LANGS) + 2)
    lines.append(header)
    lines.append(sep)
    for w, e in results["workloads"].items():
        cells = []
        for l in LANGS:
            r = e["runners"][l]
            if r["min_s"] is None:
                cells.append("—")
            else:
                cells.append(f"{fmt(r['min_s'])} / {fmt(r['median_s'])}")
        mark = "✓" if e["check_consistent"] else "✗"
        lines.append(f"| {w} | " + " | ".join(cells) +
                     f" | {e['expected_check']} | {mark} |")

    lines.append("\n## 备注\n")
    lines.append("- 表中每格为 `min / median`（秒）。")
    lines.append("- sum_i / fib / list_dict / object 为整数语义；sum_f / module 为 float64/double 语义，与六书数字同源。")
    lines.append(f"- 校验值不一致或编译失败的负载，见 results_{LS_VER}.json 的 errors 字段。")
    out = os.path.join(ROOT, f"results_{LS_VER}.md")
    with open(out, "w", encoding="utf-8") as f:
        f.write("\n".join(lines) + "\n")


if __name__ == "__main__":
    main()
