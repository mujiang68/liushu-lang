#include <cstdio>
#include <cstdint>

// 负载3：递归 fib(32)；校验值 2,178,309
static std::int64_t fib(std::int64_t n) {
    if (n < 2) return n;
    return fib(n - 1) + fib(n - 2);
}

int main() {
    std::printf("check=%lld\n", (long long)fib(32));
    return 0;
}
