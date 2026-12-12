#pragma once

#include "hud_scene.h"

namespace navshift {

struct PixelRect {
    long left;
    long top;
    long right;
    long bottom;
    bool operator==(const PixelRect&) const = default;
};

struct PixelPoint {
    long x;
    long y;
};

[[nodiscard]] PixelPoint TargetCenter(const NormalizedRect& bounds, const PixelRect& screen);
[[nodiscard]] PixelPoint ClampToScreen(PixelPoint point, const PixelRect& screen);
[[nodiscard]] float NormalizeScreenX(long x, const PixelRect& screen);
[[nodiscard]] float NormalizeScreenY(long y, const PixelRect& screen);

}  // namespace navshift
