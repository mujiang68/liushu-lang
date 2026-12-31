#六书 2.0
# 26.1.2 官方资源 · 六书脚本搭建林间木屋
# 用到的都是官方方块模型与贴图：云杉木板、云杉原木、玻璃、云杉木楼梯、云杉木门、火把、工作台、箱子
场景 = 造物_创建(1280, 720, "../官方资源/client.jar", "../官方资源/服务端/world")
空气 = 造物_方块编号(场景, "空气")
原木 = 造物_方块编号(场景, "云杉原木")
木板 = 造物_方块编号(场景, "云杉木板")
玻璃 = 造物_方块编号(场景, "玻璃")
楼梯 = 造物_方块编号(场景, "云杉木楼梯")
门 = 造物_方块编号(场景, "云杉木门")
火把 = 造物_方块编号(场景, "火把")
工作台 = 造物_方块编号(场景, "工作台")
箱子 = 造物_方块编号(场景, "箱子")
圆石 = 造物_方块编号(场景, "圆石")
虞美人 = 造物_方块编号(场景, "虞美人")
蒲公英 = 造物_方块编号(场景, "蒲公英")
短草 = 造物_方块编号(场景, "矮草丛")
说("编号 空气=" + 转文(空气) + " 木板=" + 转文(木板) + " 楼梯=" + 转文(楼梯) + " 门=" + 转文(门) + " 火把=" + 转文(火把) + " 工作台=" + 转文(工作台) + " 箱子=" + 转文(箱子))
造物_设视距(场景, 6)
造物_设视场(场景, 72.0)

# 零、在针叶林里清出一块 13×17 的林间空地（树干、树叶、蕨类清到空气；保留地表草方块）
设 xx 为 -6
当 xx <= 6:
    设 zz 为 -4
    当 zz <= 12:
        设 yy 为 77
        当 yy <= 110:
            若 造物_世界方块(场景, xx, yy, zz) 不等于 空气：
                造物_设方块(场景, xx, yy, zz, 空气)
            yy = yy + 1
        zz = zz + 1
    xx = xx + 1
说("林间空地清理完成")

# 一、清理地基并铺木地板（替换表层草方块，使地板与草地齐平）
设 dx 为 0
当 dx < 5:
    设 dz 为 0
    当 dz < 5:
        设 wx 为 -2 + dx
        设 wz 为 5 + dz
        若 dx 等于 0 或 dx 等于 4 或 dz 等于 0 或 dz 等于 4：
            造物_设方块(场景, wx, 76, wz, 圆石)
        否则：
            造物_设方块(场景, wx, 76, wz, 木板)
        设 wy 为 77
        当 wy <= 86:
            造物_设方块(场景, wx, wy, wz, 空气)
            wy = wy + 1
        dz = dz + 1
    dx = dx + 1
说("地基与地板完成")

# 二、门前小路：从出生点通向门口
设 pz 为 1
当 pz <= 4:
    造物_设方块(场景, 0, 76, pz, 圆石)
    造物_设方块(场景, 0, 77, pz, 空气)
    pz = pz + 1

# 小路两旁点缀官方原版花草
造物_设方块(场景, -1, 77, 3, 虞美人)
造物_设方块(场景, 1, 77, 2, 蒲公英)
造物_设方块(场景, -2, 77, 1, 短草)
造物_设方块(场景, 2, 77, 4, 虞美人)
造物_设方块(场景, -3, 77, 8, 短草)
造物_设方块(场景, 4, 77, 7, 蒲公英)

# 三、四面墙：转角云杉原木，墙体云杉木板，中间一层开玻璃窗
设 y 为 77
当 y <= 79:
    设 dx 为 0
    当 dx < 5:
        设 dz 为 0
        当 dz < 5:
            设 边 为 假
            若 dx 等于 0 或 dx 等于 4 或 dz 等于 0 或 dz 等于 4：
                边 = 真
            若 边：
                设 wx 为 -2 + dx
                设 wz 为 5 + dz
                设 角 为 (dx 等于 0 或 dx 等于 4) 且 (dz 等于 0 或 dz 等于 4)
                设 门位 为 dx 等于 2 且 dz 等于 0 且 (y 等于 77 或 y 等于 78)
                设 窗位 为 y 等于 78 且 ((dz 等于 0 且 (dx 等于 1 或 dx 等于 3)) 或 (dz 等于 4 且 dx 等于 2) 或 (dx 等于 0 且 dz 等于 2) 或 (dx 等于 4 且 dz 等于 2))
                若 角：
                    造物_设方块(场景, wx, y, wz, 原木)
                否则若 门位：
                    # 门洞留空，稍后装门
                    造物_设方块(场景, wx, y, wz, 空气)
                否则若 窗位：
                    造物_设方块(场景, wx, y, wz, 玻璃)
                否则：
                    造物_设方块(场景, wx, y, wz, 木板)
            dz = dz + 1
        dx = dx + 1
    y = y + 1
说("墙体与玻璃窗完成")

# 四、屋顶：两层云杉木楼梯起坡 + 屋脊
设 opts 为 ["facing=south,half=bottom,shape=straight,waterlogged=false", "facing=north,half=bottom,shape=straight,waterlogged=false", "facing=east,half=bottom,shape=straight,waterlogged=false", "facing=west,half=bottom,shape=straight,waterlogged=false"]
# 第一层屋檐 y=80
设 dx 为 0
当 dx < 5:
    设 dz 为 0
    当 dz < 5:
        设 wx 为 -2 + dx
        设 wz 为 5 + dz
        若 dz 等于 0：
            造物_设方块态(场景, wx, 80, wz, 楼梯, "facing=south,half=bottom,shape=straight,waterlogged=false")
        否则若 dz 等于 4：
            造物_设方块态(场景, wx, 80, wz, 楼梯, "facing=north,half=bottom,shape=straight,waterlogged=false")
        否则若 dx 等于 0：
            造物_设方块态(场景, wx, 80, wz, 楼梯, "facing=east,half=bottom,shape=straight,waterlogged=false")
        否则若 dx 等于 4：
            造物_设方块态(场景, wx, 80, wz, 楼梯, "facing=west,half=bottom,shape=straight,waterlogged=false")
        否则：
            造物_设方块(场景, wx, 80, wz, 木板)
        dz = dz + 1
    dx = dx + 1
# 第二层屋面 y=81
设 dx 为 1
当 dx <= 3:
    设 dz 为 1
    当 dz <= 3:
        设 wx 为 -2 + dx
        设 wz 为 5 + dz
        若 dz 等于 1：
            造物_设方块态(场景, wx, 81, wz, 楼梯, "facing=south,half=bottom,shape=straight,waterlogged=false")
        否则若 dz 等于 3：
            造物_设方块态(场景, wx, 81, wz, 楼梯, "facing=north,half=bottom,shape=straight,waterlogged=false")
        否则若 dx 等于 1：
            造物_设方块态(场景, wx, 81, wz, 楼梯, "facing=east,half=bottom,shape=straight,waterlogged=false")
        否则若 dx 等于 3：
            造物_设方块态(场景, wx, 81, wz, 楼梯, "facing=west,half=bottom,shape=straight,waterlogged=false")
        否则：
            造物_设方块(场景, wx, 81, wz, 木板)
        dz = dz + 1
    dx = dx + 1
# 屋脊 y=82
造物_设方块(场景, 0, 82, 7, 木板)
说("屋顶完成")

# 后墙外侧的圆石烟囱
设 cy 为 77
当 cy <= 85:
    造物_设方块(场景, 2, cy, 10, 圆石)
    cy = cy + 1

# 五、门、室内陈设
造物_设方块态(场景, 0, 77, 5, 门, "facing=north,half=lower,hinge=left,open=false,powered=false")
造物_设方块态(场景, 0, 78, 5, 门, "facing=north,half=upper,hinge=left,open=false,powered=false")
造物_设方块(场景, -1, 77, 6, 工作台)
造物_设方块(场景, 1, 77, 8, 箱子)
造物_设方块(场景, 0, 77, 7, 火把)
说("门与室内陈设完成")

# 六、出图
造物_设镜头(场景, 0.5, 80.6, -3.2, 0.0, 6.0)
说("外景建网格：" + 转文(造物_建网格(场景)))
造物_出图(场景, "渲染输出/木屋_01_正面全景.png")

造物_设镜头(场景, 6.0, 80.6, 1.2, -40.0, -5.0)
造物_建网格(场景)
造物_出图(场景, "渲染输出/木屋_02_斜侧视角.png")

造物_设镜头(场景, 1.2, 78.7, 5.9, -55.0, -30.0)
造物_建网格(场景)
造物_出图(场景, "渲染输出/木屋_03_室内陈设.png")

造物_设镜头(场景, 0.5, 88.0, 1.0, 0.0, -38.0)
造物_建网格(场景)
造物_出图(场景, "渲染输出/木屋_04_屋顶俯瞰.png")
说("最终状态：" + 转文(造物_状态(场景)))
