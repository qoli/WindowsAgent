#pragma once

#include "ui_types.h"

#include <cstddef>
#include <string>
#include <vector>

namespace navshift {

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
    bool anchored = true;
};

[[nodiscard]] bool IsValid(const HudScene& scene, std::wstring* reason = nullptr);
[[nodiscard]] HudScene MakeDemoScene(std::size_t selected_index, unsigned long long revision);
[[nodiscard]] std::size_t MoveSelection(const HudScene& scene, Direction direction, float aspect = 1.F);
bool MovePointer(HudScene* scene, float delta_x, float delta_y);

}  // namespace navshift
