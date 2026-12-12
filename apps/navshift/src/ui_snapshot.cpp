#include "ui_snapshot.h"

#include <cmath>

namespace navshift {

bool IsValid(const UiSnapshot& snapshot, std::wstring* reason) {
    const auto fail = [reason](const wchar_t* message) {
        if (reason != nullptr) {
            *reason = message;
        }
        return false;
    };
    if (snapshot.provider.empty() || snapshot.capture_id.empty()) {
        return fail(L"UI snapshot provider and capture id are required");
    }
    if (snapshot.pixel_width == 0 || snapshot.pixel_height == 0) {
        return fail(L"UI snapshot dimensions must be non-zero");
    }
    for (const auto& element : snapshot.elements) {
        if (element.id.empty() || element.label.empty() || element.source.empty()) {
            return fail(L"UI element id, label, and source are required");
        }
        const auto& box = element.bounds;
        if (!std::isfinite(box.left + box.top + box.right + box.bottom) || box.left < 0.0F || box.top < 0.0F || box.right > 1.0F || box.bottom > 1.0F ||
            box.left >= box.right || box.top >= box.bottom) {
            return fail(L"UI element bounds must be a non-empty normalized rectangle");
        }
    }
    return true;
}

std::vector<UiElement> BoxedElements(const UiSnapshot& snapshot) {
    std::vector<UiElement> result;
    for (const auto& element : snapshot.elements) {
        if (element.interactable) {
            result.push_back(element);
        }
    }
    return result;
}

}  // namespace navshift
