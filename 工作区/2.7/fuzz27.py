import random, subprocess, os, sys
B="/home/user/Doubao/chats/38462235180429826/六书完美移植/引擎/六书2/bin/六书_linux"
G="/home/user/Doubao/chats/38462235180429826/六书完美移植/游戏"
random.seed(2701)
def run_interp(p):
    return subprocess.run([B,p],capture_output=True,text=True,cwd=G)
def run_native(p,out):
    r=subprocess.run([B,"--原生编译",p,out],capture_output=True,text=True,cwd=G)
    if r.returncode!=0: return r,None
    r2=subprocess.run([out],capture_output=True,text=True)
    return r,r2
bad=0; checks=0
for i in range(40):
    L=["#六书 2.7"]
    kind=random.choice(["loop","loop","loop2","fn","mix"])
    if kind in ("loop","loop2","mix"):
        st=random.choice([0,1,-7,3,10])
        step=random.choice([1,2,3,-1,-2])
        n=random.randint(0,25)
        op=random.choice(["<=","<"])
        if step>0:
            bound=st+step*random.randint(0,n)
        else:
            op=random.choice([">=",">"])
            bound=st+step*random.randint(0,n)
        L.append(f"设 iv 为 {st}")
        L.append(f"设 a 为 {random.choice([0,1,-2,0.5])}")
        L.append(f"设 b 为 {random.choice([0,5,-3])}")
        use2 = random.random()<0.6
        L.append(f"当 iv {op} {bound}：")
        terms=[]
        # accumulator a: c2*iv*iv + c1*iv + c0
        c2=random.choice([0,0,1,-1,2]); c1=random.choice([0,1,-1,2,-3]); c0=random.choice([0,1,-2,5])
        def polyvar(v,c2,c1,c0):
            parts=[]
            if c2: parts.append(f"{c2} * {v} * {v}" if c2 not in (1,-1) else (f"{v} * {v}" if c2==1 else f"-{v} * {v}"))
            if c1: parts.append(f"{c1} * {v}" if abs(c1)!=1 else (v if c1==1 else f"-{v}"))
            if c0 or not parts: parts.append(str(c0))
            return " + ".join(parts)
        pa=polyvar("iv",c2,c1,c0)
        L.append(f"    a = a + {pa}")
        if use2:
            c2b=random.choice([0,1]); c1b=random.choice([0,1,-2]); c0b=random.choice([0,3])
            pb=polyvar("iv",c2b,c1b,c0b)
            sgn=random.choice(["+","-"])
            L.append(f"    b = b {sgn} {pb}")
        L.append(f"    iv = iv + {step}")
        L.append("说 iv, a, b" if use2 else "说 iv, a")
    if kind in ("fn","mix"):
        n0=random.randint(0,12)
        # typed-style recursive numeric function
        if random.random()<0.5:
            L += ["法 累(甲)：", "    若 甲 小于 1：", "        返 0", "    返 甲 * 甲 + 累(甲 - 1)", f"说 累({n0})"]
        else:
            L += ["法 阶(甲)：", "    若 甲 小于 2：", "        返 1", "    返 甲 * 阶(甲 - 1)", f"说 阶({n0 % 9})"]
        if kind=="mix":
            L += ["法 折(甲, 乙)：", "    若 甲 大于 乙：", "        返 甲 - 乙", "    返 乙 - 甲", f"说 折({n0}, 5)"]
    if kind=="loop2":
        # float loop with non-integer step term (guard should reject)
        L += ["设 f 为 0", "设 g 为 1", "设 lim 为 12", "当 g <= lim：", "    f = f + g * 0.5", "    g = g + 1", "说 f, g"]
    src="\n".join(L)+"\n"
    p=f"/tmp/fz27_{i}.ls"; open(p,"w").write(src)
    r1=run_interp(p)
    rc,rn=run_native(p,f"/tmp/fz27_{i}")
    checks+=1
    ok = (r1.returncode==0 and rn is not None and rn.returncode==0 and r1.stdout==rn.stdout)
    if not ok:
        bad+=1; print("BAD",i,"kind",kind,"interp rc",r1.returncode,"native rc",rn.returncode if rn else None)
        print("STDOUT I:",repr(r1.stdout),"N:",repr(rn.stdout if rn else None))
        print("STDERR I:",r1.stderr[:300],"N:",rn.stderr[:300] if rn else rc.stderr[:300])
        print(src)
print(f"fuzz27 done: {checks} programs, bad={bad}")
sys.exit(1 if bad else 0)
