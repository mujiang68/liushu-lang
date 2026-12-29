#include <cstdio>
#include <cstdint>

// 负载5：类字段读写 + 方法调用循环；校验值 60,000,300,000
struct Point {
    std::int64_t a = 0;
    std::int64_t b = 0;

    std::int64_t calc(std::int64_t x) {
        a += x;
        b = a * 2;
        return a + b;
    }
};

int main() {
    std::int64_t acc = 0;
    for (std::int64_t i = 1; i <= 200000; ++i) {
        Point p;
        acc += p.calc(i);
    }
    std::printf("check=%lld\n", (long long)acc);
    return 0;
}
