#include "omniparser_ui_adapter.h"

#include <utility>

namespace navshift {

bool OmniParserUiAdapter::Adapt(
    const std::wstring& capture_id,
    std::uint32_t pixel_width,
    std::uint32_t pixel_height,
    const std::vector<OmniParserElement>& parsed_content,
    UiSnapshot* snapshot,
    std::wstring* error) {
    if (snapshot == nullptr) {
        *error = L"OmniParser UI adapter requires an output snapshot";
        return false;
    }
    UiSnapshot candidate{L"microsoft/OmniParser-v2.0", capture_id, pixel_width, pixel_height, {}};
    candidate.elements.reserve(parsed_content.size());
    for (const auto& parsed : parsed_content) {
        if (parsed.type != L"icon" && parsed.type != L"text") {
            *error = L"OmniParser element has unsupported type: " + parsed.type;
            return false;
        }
        const std::wstring label = parsed.content.empty()
            ? (parsed.type == L"icon" ? L"Icon " : L"Text ") + parsed.id
            : parsed.content;
        candidate.elements.push_back(UiElement{
            parsed.id,
            label,
            parsed.source,
            {parsed.bbox_xyxy[0], parsed.bbox_xyxy[1], parsed.bbox_xyxy[2], parsed.bbox_xyxy[3]},
            parsed.interactivity,
        });
    }
    if (!IsValid(candidate, error)) {
        return false;
    }
    *snapshot = std::move(candidate);
    return true;
}

}  // namespace navshift
