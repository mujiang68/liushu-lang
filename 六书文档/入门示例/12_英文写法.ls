#六书 2.6
# 教什么：2.6 新增的英文关键字别名（和中文关键字完全等价，可混写）。
# 怎么运行：六书完美移植/引擎/六书2/bin/六书_linux 入门示例/12_英文写法.ls
# 会看到什么：用英文关键字完成求和、判断、类与异常的一段示例。
# 注意：in / to / set / say 等已是保留字，不要拿来当变量名。

let total = 0
for item in [1, 2, 3]：
    total += item

if total 大于 2：
    print("合计 =", total)
elif total 等于 2：
    print("刚好 2")
else：
    print("太小")

# function / return 对应 法 / 返
function 平方(数)：
    return 数 * 数

print(平方(5))

# class / self 对应 类 / 自我
class 学生：
    function 构造(姓名)：
        self.姓名 = 姓名

enum 颜色：红, 绿, 蓝

# try / catch / throw 对应 尝试 / 捕获 / 抛出
try：
    throw "演示一下抛出"
catch 问题：
    print(问题)
