#include <cstdio>

// 负载2：1e7 次 double 累加循环；校验值 5,000,000.0
int main() {
    double sum = 0.0;
    double i = 1.0;
    while (i <= 10000000.0) {
        sum += 0.5;
        i += 1.0;
    }
    std::printf("check=%.1f\n", sum);
    return 0;
}
