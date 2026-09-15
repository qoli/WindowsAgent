#pragma once

#include "ui_snapshot.h"

#include <array>
#include <string>
#include <vector>

namespace navshift {

struct OmniParserElement {
    std::wstring id;
    std::wstring type;
    std::wstring content;
    std::wstring source;
    std::array<float, 4> bbox_xyxy;
    bool interactivity;
};

class OmniParserUiAdapter final {
public:
    static bool Adapt(
        const std::wstring& capture_id,
        std::uint32_t pixel_width,
        std::uint32_t pixel_height,
        const std::vector<OmniParserElement>& parsed_content,
        UiSnapshot* snapshot,
        std::wstring* error);
};

}  // namespace navshift
