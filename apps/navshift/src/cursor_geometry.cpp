#include "cursor_geometry.h"

#include <algorithm>
#include <cmath>

namespace navshift {
namespace {

long Dimension(long start, long end) {
    return std::max(1L, end - start);
}

}  // namespace

PixelPoint TargetCenter(const NormalizedRect& bounds, const PixelRect& screen) {
    const double center_x = (static_cast<double>(bounds.left) + static_cast<double>(bounds.right)) * 0.5;
    const double center_y = (static_cast<double>(bounds.top) + static_cast<double>(bounds.bottom)) * 0.5;
    return ClampToScreen(
        PixelPoint{
            screen.left + std::lround(center_x * static_cast<double>(Dimension(screen.left, screen.right))),
            screen.top + std::lround(center_y * static_cast<double>(Dimension(screen.top, screen.bottom))),
        },
        screen);
}

PixelPoint ClampToScreen(PixelPoint point, const PixelRect& screen) {
    point.x = std::clamp(point.x, screen.left, screen.right - 1);
    point.y = std::clamp(point.y, screen.top, screen.bottom - 1);
    return point;
}

float NormalizeScreenX(long x, const PixelRect& screen) {
    return std::clamp(
        static_cast<float>(x - screen.left) / static_cast<float>(Dimension(screen.left, screen.right)),
        0.0F,
        1.0F);
}

float NormalizeScreenY(long y, const PixelRect& screen) {
    return std::clamp(
        static_cast<float>(y - screen.top) / static_cast<float>(Dimension(screen.top, screen.bottom)),
        0.0F,
        1.0F);
}

}  // namespace navshift
