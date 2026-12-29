#include <cstdio>
#include <cstdint>

// 负载1：1e7 次整数累加循环；校验值 50,000,005,000,000
int main() {
    std::int64_t sum = 0;
    std::int64_t i = 1;
    while (i <= 10000000) {
        sum += i;
        ++i;
    }
    std::printf("check=%lld\n", (long long)sum);
    return 0;
}
