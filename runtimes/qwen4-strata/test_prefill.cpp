#include "wa_prefill.hpp"

#include <cassert>
#include <memory>

int main() {
    // Simulate an indivisible dispatch at the start and at the end, plus two
    // per layer. A stop before group k must issue exactly k whole groups.
    using Op = std::unique_ptr<int>;
    for (int group = 1; group <= 40; ++group) {
        const int count = (40 + group - 1) / group;
        for (int stop = 0; stop <= count; ++stop) {
            wa_pp::Groups<Op> parts(group);
            std::vector<Op> graph;
            graph.push_back(std::make_unique<int>(0));
            for (int i = 0; i < 40; ++i) {
                parts.begin(i, graph);
                graph.push_back(std::make_unique<int>(2 * i + 1));
                graph.push_back(std::make_unique<int>(2 * i + 2));
            }
            graph.push_back(std::make_unique<int>(81));
            int issued = 0, ops = 0;
            const bool ok = parts.submit(graph, [&] { return issued == stop; }, [&](const auto& batch) {
                assert(!batch.empty());
                for (const auto& op : batch) {
                    assert(*op == ops);
                    ++ops;
                }
                ++issued;
            });
            assert(issued == stop && ok == (stop == count));
            if (ok) {
                assert(ops == 82);
            } else {
                assert(parts.completed() == stop * group);
                assert(ops == (stop ? 1 + stop * group * 2 : 0));
            }
        }
    }
}
