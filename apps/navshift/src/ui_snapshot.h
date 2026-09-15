#pragma once

#include "ui_types.h"

#include <cstdint>
#include <string>
#include <vector>

namespace navshift {

struct UiElement {
    std::wstring id;
    std::wstring label;
    std::wstring source;
    NormalizedRect bounds;
    bool interactable;
};

struct UiSnapshot {
    std::wstring provider;
    std::wstring capture_id;
    std::uint32_t pixel_width;
    std::uint32_t pixel_height;
    std::vector<UiElement> elements;
};

[[nodiscard]] bool IsValid(const UiSnapshot& snapshot, std::wstring* reason = nullptr);
[[nodiscard]] std::vector<UiElement> BoxedElements(const UiSnapshot& snapshot);

class UiAdapter {
public:
    virtual ~UiAdapter() = default;
    virtual bool Capture(UiSnapshot* snapshot, std::wstring* error) = 0;
};

}  // namespace navshift
