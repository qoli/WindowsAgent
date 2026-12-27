#include "pad.h"

#include <algorithm>
#include <cmath>

namespace navshift {

std::uint32_t DecodeHid(const unsigned char* buttons, bool ultimate) {
    constexpr ControllerButton actions[]{controller_a, controller_b, controller_x, controller_y, lb, rb,
                                         lt,           rt,           view,         menu,         ls, rs};
    constexpr int xbox_layout[]{0, 1, 3, 4, 6, 7, 8, 9, 10, 11, 13, 14};
    constexpr int sony_layout[]{1, 2, 0, 3, 4, 5, 6, 7, 8, 9, 10, 11};
    std::uint32_t result = 0;
    for (int i = 0; i < 12; ++i) {
        if (buttons[ultimate ? xbox_layout[i] : sony_layout[i]] & 0x80U)
            result |= actions[i];
    }
    return result;
}

float NormalizeAxis(long value, int deadzone) {
    const float range = value < 0 ? 32768.F : 32767.F;
    const float magnitude = std::abs(static_cast<float>(value));
    return std::copysign(std::clamp((magnitude - deadzone) / (range - deadzone), 0.F, 1.F),
                         static_cast<float>(value));
}

ControllerState DecodeXbox(std::uint16_t buttons, unsigned char left, unsigned char right, short lx, short ly,
                           short rx, short ry) {
    ControllerState state{true, buttons};
    state.left_trigger = left;
    state.right_trigger = right;
    if (left > 30)
        state.buttons |= lt;
    if (right > 30)
        state.buttons |= rt;
    state.left_x = NormalizeAxis(lx, 7849);
    state.left_y = -NormalizeAxis(ly, 7849);
    state.right_x = NormalizeAxis(rx, 8689);
    state.right_y = -NormalizeAxis(ry, 8689);
    return state;
}

} // namespace navshift
