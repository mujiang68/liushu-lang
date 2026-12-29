#include <cstdio>
#include "helpers.hpp"

// 负载6：命名空间 / 多 cpp 函数调用分发；校验值 41,671,041,737,500（double）
int main() {
    double acc = 0.0;
    for (int i = 1; i <= 50000; ++i) {
        double x = (double)i;
        acc += helpers::square(x) + helpers::double_(x) + helpers::half(x);
    }
    std::printf("check=%.0f\n", acc);
    return 0;
}
