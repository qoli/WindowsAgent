#pragma once

#include <cstddef>
#include <string>
#include <vector>

namespace navshift {

struct NormalizedRect {
    float left;
    float top;
    float right;
    float bottom;
};

struct HudTarget {
    std::wstring id;
    std::wstring label;
    NormalizedRect bounds;
};

enum class Direction {
    left,
    right,
    up,
    down,
};

struct HudScene {
    std::wstring title;
    std::wstring status;
    std::vector<HudTarget> targets;
    std::size_t selected_index;
    float pointer_x;
    float pointer_y;
    bool pointer_visible;
    unsigned long long revision;
};

[[nodiscard]] bool IsValid(const HudScene& scene, std::wstring* reason = nullptr);
[[nodiscard]] HudScene MakeDemoScene(std::size_t selected_index, unsigned long long revision);
[[nodiscard]] std::size_t MoveSelection(const HudScene& scene, Direction direction);
bool MovePointer(HudScene* scene, float delta_x, float delta_y);

}  // namespace navshift
