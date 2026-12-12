#include "screen_parser.h"

#include <algorithm>
#include <cmath>
#include <sstream>

namespace navshift {
namespace {
constexpr const wchar_t* labels[] = {L"Table",        L"Column/Browser",
                                     L"Button",       L"Utility Button",
                                     L"App Icon",     L"Navigation Bar",
                                     L"Status Bar",   L"Search Field",
                                     L"Toolbar",      L"Tooltip",
                                     L"Video",        L"Tab Bar",
                                     L"Side Bar",     L"Slider",
                                     L"Picker",       L"ContextMenu",
                                     L"DockMenu",     L"EditMenu",
                                     L"Image",        L"Scroll",
                                     L"Switch",       L"File Icon",
                                     L"Chart",        L"Window",
                                     L"Screen",       L"List",
                                     L"List Item",    L"PopUp Menu",
                                     L"Steppers",     L"Toggles",
                                     L"Text Input",   L"Rating Indicator",
                                     L"Checkbox",     L"Radiobox",
                                     L"Select",       L"Avatar",
                                     L"Badge",        L"Alert",
                                     L"Progress bar", L"Bottom navigation",
                                     L"Breadcrumb",   L"Page control",
                                     L"Link",         L"Menu",
                                     L"Pagination",   L"Tab",
                                     L"Search Bar",   L"Date-Time picker",
                                     L"Calendar",     L"Text",
                                     L"Heading",      L"Code snippet",
                                     L"Carousel",     L"Notification",
                                     L"Logo"};

int Priority(int type) {
    switch (type) {
    case 2:
    case 3:
    case 4:
    case 7:
    case 13:
    case 14:
    case 20:
    case 21:
    case 28:
    case 29:
    case 30:
    case 32:
    case 33:
    case 34:
    case 42:
    case 45:
    case 46:
    case 47:
        return 2;
    case 10:
    case 18:
    case 26:
    case 35:
    case 40:
    case 41:
    case 44:
    case 49:
    case 54:
        return 1;
    default:
        return 0;
    }
}

bool Duplicate(NormalizedRect a, NormalizedRect b) {
    const float w = std::max(0.F, std::min(a.right, b.right) - std::max(a.left, b.left));
    const float h = std::max(0.F, std::min(a.bottom, b.bottom) - std::max(a.top, b.top));
    const float area = (a.right - a.left) * (a.bottom - a.top) + (b.right - b.left) * (b.bottom - b.top);
    return w * h > .6F * (area - w * h);
}
} // namespace

bool DecodeScan(const std::string& reply, unsigned long long sequence, int width, int height, UiSnapshot* result,
                std::wstring* error) {
    *error = L"Invalid ScreenParser reply";
    if (reply.starts_with("ERR ")) {
        *error = std::wstring(reply.begin() + 4, reply.end());
        return false;
    }
    std::istringstream input(reply);
    input.imbue(std::locale::classic());
    std::string tag;
    unsigned long long id;
    int w, h, count;
    if (!(input >> tag >> id >> w >> h >> count) || tag != "OK" || id != sequence || w != width || h != height ||
        w <= 0 || h <= 0 || count < 0 || count > 700)
        return false;
    UiSnapshot next{
        L"ScreenParser-v2", std::to_wstring(id), static_cast<unsigned>(w), static_cast<unsigned>(h), {}};
    struct Choice {
        int priority;
        float score;
        std::size_t index;
    };
    std::vector<Choice> order;
    for (int i = 0; i < count; ++i) {
        int type;
        float confidence, l, t, r, b;
        if (!(input >> type >> confidence >> l >> t >> r >> b) || type < 0 ||
            type >= static_cast<int>(std::size(labels)) || !std::isfinite(confidence) || confidence < 0 ||
            confidence > 1)
            return false;
        next.elements.push_back(
            {std::to_wstring(i), labels[type], L"DirectML", {l / w, t / h, r / w, b / h}, false});
        if (Priority(type) && r - l >= 5 && b - t >= 5 && (r - l) * (b - t) < .4F * w * h)
            order.push_back({Priority(type), confidence, next.elements.size() - 1});
    }
    if (!(input >> std::ws).eof() || !IsValid(next, error))
        return false;
    std::stable_sort(order.begin(), order.end(), [](Choice a, Choice b) {
        return a.priority != b.priority ? a.priority > b.priority : a.score > b.score;
    });
    for (const auto& choice : order) {
        auto& e = next.elements[choice.index];
        e.interactable = std::none_of(next.elements.begin(), next.elements.end(), [&](const auto& other) {
            return other.interactable && Duplicate(e.bounds, other.bounds);
        });
    }
    *result = std::move(next);
    error->clear();
    return true;
}
} // namespace navshift
