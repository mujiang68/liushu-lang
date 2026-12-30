import random, subprocess, os, sys
B="/home/user/Doubao/chats/38462235180429826/六书完美移植/引擎/六书2/bin/六书_linux"
G="/home/user/Doubao/chats/38462235180429826/六书完美移植/游戏"
random.seed(2801)
os.makedirs("/tmp/fzmod28", exist_ok=True)
def run_interp(p):
    return subprocess.run([B,p],capture_output=True,text=True,cwd=G)
def run_native(p,out):
    r=subprocess.run([B,"--原生编译",p,out],capture_output=True,text=True,cwd=G)
    if r.returncode!=0: return r,None
    r2=subprocess.run([out],capture_output=True,text=True)
    return r,r2
bad=0; checks=0
for i in range(36):
    kind=random.choice(["obj","objnew","objdemote","list","dict","module"])
    L=["#六书 2.8"]
    if kind=="obj":
        d0=random.choice([0,1,-2,0.5]); d1=random.choice([0,3,-1]); k=random.choice([1,2,3]); n=random.randint(0,60); step=random.choice([1,2])
        L += ["类 样例类：",
              f"    属性 甲 为 {d0}",
              f"    属性 乙 为 {d1}",
              "    法 构造()：",
              f"        自我.甲 = {d0}",
              f"        自我.乙 = {d1}",
              "    法 推进(增量: 数) -> 数：",
              "        自我.甲 = 自我.甲 + 增量",
              f"        自我.乙 = 自我.乙 + 自我.甲 * {k}",
              "        返 自我.甲 + 自我.乙",
              "设 对象 = 新建 样例类()",
              "设 合计 = 0",
              f"遍历 号 从 1 到 {n} 步 {step}：",
              f"    合计 = 合计 + 对象.推进(号 * {k})",
              "说 合计, 对象.甲, 对象.乙"]
    elif kind=="objnew":
        k=random.choice([1,2,-1]); n=random.randint(0,80)
        L += ["类 点例：",
              "    属性 甲 为 1",
              "    属性 乙 为 2",
              "    法 构造(起点: 数)：",
              "        自我.甲 = 起点",
              "        自我.乙 = 起点 * 2",
              "    法 进(增量: 数) -> 数：",
              "        自我.甲 = 自我.甲 + 增量",
              f"        自我.乙 = 自我.乙 + 自我.甲 * {k}",
              "        返 自我.甲 + 自我.乙",
              "设 合计 = 0",
              f"遍历 号 从 1 到 " + str(n) + "：",
              "    设 临时 = 新建 点例(号)",
              "    合计 = 合计 + 临时.进(号)",
              "说 合计"]
    elif kind=="objdemote":
        n=random.randint(4,40)
        L += ["类 降例：",
              "    属性 甲 为 0",
              "    属性 乙 为 5",
              "    法 构造()：",
              "        自我.甲 = 0",
              "        自我.乙 = 5",
              "    法 算(增量: 数) -> 数：",
              "        自我.甲 = 自我.甲 + 增量",
              "        自我.乙 = 自我.乙 + 1",
              "        返 自我.甲 + 自我.乙",
              "法 改字段(对象参, 数值参)：",
              "    对象参.甲 = 数值参",
              "设 对象 = 新建 降例()",
              "设 合计 = 0",
              f"遍历 号 从 1 到 " + str(n) + "：",
              "    若 号 % 4 == 0：",
              "        对象.甲 = \"文字\"",
              "        说 对象.甲",
              "        对象.甲 = 号",
              "    否则：",
              "        合计 = 合计 + 对象.算(号)",
              f"若 {n} % 2 == 0：",
              "    改字段(对象, 7)",
              "说 合计, 对象.甲, 对象.乙"]
    elif kind=="list":
        n=random.randint(0,60); k=random.choice([1,2,-1,3])
        L += ["设 样本 = []",
              f"遍历 号 从 1 到 " + str(n) + "：",
              f"    附加(样本, 号 * {k})",
              "    若 号 % 7 == 0：",
              "        样本[号 - 1] = 号 + 100",
              "设 合计 = 0",
              "遍历 项 在 样本：",
              "    合计 = 合计 + 项",
              "说 长度(样本), 合计",
              f"若 " + str(n) + " > 0：",
              "    说 样本[0], 样本[-1]",
              "附加(样本, \"尾项\")",
              "说 长度(样本), 样本[-1]",
              f"若 " + str(n) + " > 0：",
              "    样本[0] = \"首项\"",
              "    说 样本[0], 包含(样本, \"首项\")"]
    elif kind=="dict":
        n=random.randint(0,40); k=random.choice([1,2,-1,3])
        L += ["设 表 = {}",
              f"遍历 号 从 1 到 " + str(n) + "：",
              f"    表[号] = 号 * {k} + 1",
              "设 合计 = 0",
              "遍历 号 从 1 到 " + str(n) + "：",
              "    合计 = 合计 + 表[号]",
              "说 长度(表), 合计",
              f"若 " + str(n) + " > 0：",
              "    说 表[1], 表[" + str(n) + "]",
              "表[1000] = \"文值\"",
              "说 长度(表), 表[1000]",
              f"若 " + str(n) + " > 0：",
              "    表[1] = 88",
              "    说 表[1], 表[" + str(n) + "]"]
    else:
        k=random.choice([1,2,-1,3]); c=random.choice([0,1,-2]); n=random.randint(0,50); m=random.randint(0,8)
        with open("/tmp/fzmod28/助手.ls","w") as f:
            f.write("#六书 2.8\n模块 助手\n法 平方(甲: 数) -> 数：\n    返 甲 * 甲\n法 线性(甲: 数) -> 数：\n    返 甲 * " + str(k) + " + " + str(c) + "\n法 递推(甲: 数) -> 数：\n    若 甲 < 2：\n        返 1\n    返 甲 * 递推(甲 - 1)\n导出 平方, 线性, 递推\n")
        L += ["引入 \"fzmod28/助手\" 为 助",
              "设 合计 = 0",
              f"遍历 号 从 1 到 " + str(n) + "：",
              "    合计 = 合计 + 助.平方(号) + 助.线性(号)",
              "说 合计",
              f"说 助.递推({m})"]
    src="\n".join(L)+"\n"
    p=f"/tmp/fz28_{i}.ls"; open(p,"w").write(src)
    r1=run_interp(p)
    rc,rn=run_native(p,f"/tmp/fz28_{i}")
    checks+=1
    ok = (r1.returncode==0 and rn is not None and rn.returncode==0 and r1.stdout==rn.stdout)
    if not ok:
        bad+=1; print("BAD",i,"kind",kind,"interp rc",r1.returncode,"native rc",rn.returncode if rn else None)
        print("STDOUT I:",repr(r1.stdout),"N:",repr(rn.stdout if rn else None))
        print("STDERR I:",r1.stderr[:500],"N:",rn.stderr[:500] if rn else rc.stderr[:500])
        print(src)
print(f"fuzz28 done: {checks} programs, bad={bad}")
sys.exit(1 if bad else 0)
