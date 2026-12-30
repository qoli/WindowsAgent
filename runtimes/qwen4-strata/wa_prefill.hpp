#pragma once

#include <charconv>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <functional>
#include <vector>

namespace wa_pp {

inline int layers() {
    static const int count = [] {
        const char* text = std::getenv("STRATA_METAL_PP_LAYERS");
        int n = 0;
        if (text && *text && *text != '0' && !std::getenv("STRATA_PROMPT_KPROF")) {
            const char* end = text + std::strlen(text);
            auto result = std::from_chars(text, end, n);
            if (result.ec == std::errc{} && result.ptr == end && n >= 1 && n <= 40) return n;
        }
        std::fprintf(stderr, "strata metal: expected STRATA_METAL_PP_LAYERS=1..40 with kernel profiling off\n");
        std::exit(2);
    }();
    return count;
}

// Keep each layer's dispatches and barriers in order. Any pending fold
// belongs to the first group. Final normalization belongs to the last.
template<class Dispatch>
class Groups {
    using Graph = std::vector<Dispatch>;
    std::vector<Graph> full_;
    int width_;
    int completed_ = 0;

public:
    explicit Groups(int width) : width_(width) {}

    void begin(int layer, Graph& current) {
        if (layer > 0 && layer % width_ == 0) {
            full_.emplace_back().swap(current);
            current.reserve(full_.back().size());
        }
    }

    // Each submission waits for completion, including on GPU error. Never
    // queue a later group speculatively. A false result invalidates the
    // entire in-progress chunk, even the layers that have already run.
    template<class Submit>
    bool submit(const Graph& tail, const std::function<bool()>& stop, Submit run) {
        for (const auto& group : full_) {
            if (stop && stop()) return false;
            run(group);
            completed_ += width_;
        }
        if (stop && stop()) return false;
        run(tail);
        return true;
    }

    int completed() const { return completed_; }
};

}  // namespace wa_pp
