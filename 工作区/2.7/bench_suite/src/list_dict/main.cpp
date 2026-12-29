#include <cstdio>
#include <cstdint>
#include <vector>
#include <unordered_map>

// 负载4：列表追加+遍历求和；字典插入+查找求和；校验值 7,500,100,000
int main() {
    std::vector<std::int64_t> arr;
    arr.reserve(100000);
    for (std::int64_t i = 1; i <= 100000; ++i) arr.push_back(i);

    std::int64_t list_sum = 0;
    for (auto v : arr) list_sum += v;

    std::unordered_map<std::int64_t, std::int64_t> m;
    m.reserve(50000);
    for (std::int64_t i = 1; i <= 50000; ++i) m[i] = i * 2;

    std::int64_t dict_sum = 0;
    for (std::int64_t i = 1; i <= 50000; ++i) dict_sum += m[i];

    std::printf("check=%lld\n", (long long)(list_sum + dict_sum));
    return 0;
}
