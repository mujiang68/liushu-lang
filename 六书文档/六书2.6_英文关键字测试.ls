#六书 2.6
# 2.6 英文关键字别名测试：英文写法与中文规范写法完全等价，解释器 + 原生编译结果应一致。
# 覆盖：if/elif/else、while、for-in、from-to-step、function/fn/def、return、
#       let/var/const、and/or/not、true/false/null、class/extends/new/self/this、
#       try/catch/finally/throw、interface/implements、enum、match/case、
#       break/continue、print、module/export/import/as。

# ---- 1. 变量声明：let / var / const；输出 print / say ----
let a = 1
var b = 2
const 倍数 = 10
print(a + b)
say("倍数=" + 转文(倍数))

# ---- 2. if / elif / else ----
function 等级(分) -> 文:
    if 分 >= 90:
        return "优"
    elif 分 >= 60:
        return "及格"
    else:
        return "不及格"
断言等于(等级(95), "优")
断言等于(等级(70), "及格")
断言等于(等级(30), "不及格")

# ---- 3. while + break / continue ----
fn 循环数(上限):
    let 合计 = 0
    let i = 0
    while i < 上限:
        i += 1
        if i == 2:
            continue
        if i == 5:
            break
        合计 += i
    return 合计
断言等于(循环数(6), 1 + 3 + 4)

# ---- 4. for-in；from-to-step（step 英文别名）----
def 求和列(列):
    let s = 0
    for x in 列:
        s += x
    return s
断言等于(求和列([1, 2, 3, 4]), 10)

let 区间 = [x 遍历 x 从 1 到 5]
断言等于(区间, [1, 2, 3, 4])
let 步长 = [x 遍历 x 从 1 到 10 step 2]
断言等于(步长, [1, 3, 5, 7, 9])

# ---- 5. 布尔与空：and / or / not；true / false / null ----
断言(真 and 真)
断言(假 or 真)
断言(not 假)
断言等于(空, null)
断言等于(真, true)
断言等于(假, false)

# ---- 6. class / extends / new / self / this（构造方法沿用规范名「构造」）----
class 动物:
    属性 名字 为 "?"
    法 构造(名字):
        self.名字 = 名字
    fn 介绍() -> 文:
        return this.名字

class 狗 extends 动物:
    fn 叫声() -> 文:
        return self.名字 + "汪汪"

let 阿黄 = new 狗("阿黄")
断言等于(阿黄.介绍(), "阿黄")
断言等于(阿黄.叫声(), "阿黄汪汪")

# ---- 7. interface / implements ----
interface 会叫:
    fn 叫声() -> 文

class 猫 implements 会叫:
    fn 叫声() -> 文:
        return "喵喵"
断言(属于(new 猫(), "会叫"))

# ---- 8. enum ----
enum 颜色: 红, 绿, 蓝
断言等于(颜色.红 != 颜色.绿, 真)

# ---- 9. match / case ----
fn 数名(值) -> 文:
    match 值:
        case 1:
            return "一"
        case 2, 3:
            return "二三"
        else:
            return "其他"
断言等于(数名(2), "二三")
断言等于(数名(9), "其他")

# ---- 10. try / catch / finally / throw ----
let 收尾 = []
fn 带最后(标志):
    try:
        if 标志:
            throw "主动错"
    catch 错:
        附加(收尾, "捕获:" + 错)
    finally:
        附加(收尾, "最后")
带最后(真)
断言等于(收尾, ["捕获:主动错", "最后"])

# ---- 11. module / export / import / as（复用既有 2.5 模块夹具）----
module 英文测试模块
export 阿黄
import "六书2.5_测试模块/几何" as 几何
断言等于(几何.平方(4), 16)

说 "英文关键字测试通过"
