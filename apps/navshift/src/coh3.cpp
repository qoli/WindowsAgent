#include "controls.h"

#include <algorithm>
#include <cmath>

namespace navshift {
namespace {
// Measured in the 2560 x 1440 battle HUD. The map and command grid are
// anchored to opposite lower corners. T sits left of Q on the first row only.
PixelPoint Anchor(Coh3Focus focus, int column, int row, PixelRect screen) {
    const auto scale = [&](int pixels) { return std::lround(pixels * ((screen.bottom - screen.top) / 1440.0)); };
    if (focus == Coh3Focus::minimap)
        return ClampToScreen({screen.left + scale(264), screen.bottom - scale(326)}, screen);
    const int from_right = column < 0 ? 400 : 316 - column * 89;
    return ClampToScreen({screen.right - scale(from_right), screen.bottom - scale(225 - row * 87)}, screen);
}

int ShortcutKey(std::uint32_t direction) {
    if (direction == controller_dpad_up)
        return 0xbc; // VK_OEM_COMMA, next idle infantry
    if (direction == controller_dpad_down)
        return 0xbe; // VK_OEM_PERIOD, next idle vehicle
    return 'M';
}

constexpr auto clicks = controller_a | controller_b | rt | lt;
constexpr auto dpad = controller_dpad_up | controller_dpad_down | controller_dpad_left | controller_dpad_right;
} // namespace

bool Controls::TickCoh3(std::uint32_t buttons, std::uint32_t previous, bool move, PixelPoint cursor,
                        PixelRect screen, Actions& out) {
    const auto pressed = buttons & ~previous;
    auto& state = coh3_;
    if (state.shortcut) {
        // Releasing View first must never recall a control group.
        if (buttons & state.shortcut)
            out.held = {ShortcutKey(state.shortcut)};
        else if (!(buttons & dpad))
            state.shortcut = 0;
        return true;
    }
    if (state.focus == Coh3Focus::battlefield) {
        if ((buttons | previous) & (clicks | lb | menu))
            return false;
        const auto direction = pressed & dpad;
        if ((buttons & view) && (direction == controller_dpad_up || direction == controller_dpad_down ||
                                 direction == controller_dpad_right)) {
            state.shortcut = direction;
            out.held = {ShortcutKey(direction)};
            return true;
        }
        if ((buttons & view) && direction == controller_dpad_left)
            state.focus = Coh3Focus::minimap;
        else if ((pressed & controller_y) && !(buttons & view))
            state.focus = Coh3Focus::commands;
        else
            return false;
        state.origin = cursor;
        last_tap_ = 0;
        out.target = Anchor(state.focus, 0, 0, screen);
        out.dx = out.dy = 0;
        return true;
    }

    out.view_help = false;
    // WindowsInput moves before sending button-up. Defer the return warp by
    // one poll so a grid click never becomes a drag across the battlefield.
    if (state.returning || (!state.mouse && (pressed & (controller_b | controller_y | rs)))) {
        out.target = ClampToScreen(state.origin, screen);
        out.dx = out.dy = 0;
        Reset();
        // A released click already provided a neutral frame. Allow immediate
        // targeting, but never pass a held cancel or trigger to the game.
        blocked_ = buttons != 0;
        return true;
    }
    if (state.mouse) {
        out.dx = out.dy = 0;
        if (buttons & (state.mouse == mouse_left ? (controller_a | rt) : lt))
            out.held = {state.mouse};
        else
            state.returning = true;
        return true;
    }
    if (state.focus == Coh3Focus::commands && move) {
        if (buttons & controller_dpad_up)
            state.row = std::max(0, state.row - 1);
        else if (buttons & controller_dpad_down)
            state.row = std::min(2, state.row + 1);
        else
            state.column += (buttons & controller_dpad_left) ? -1 : 1;
        state.column = std::clamp(state.column, state.row == 0 ? -1 : 0, 3);
        out.target = Anchor(state.focus, state.column, state.row, screen);
        out.dx = out.dy = 0;
    }
    if (pressed & (controller_a | rt))
        state.mouse = mouse_left;
    else if (state.focus == Coh3Focus::minimap && (pressed & lt))
        state.mouse = mouse_right;
    if (state.mouse) {
        out.dx = out.dy = 0;
        out.held = {state.mouse};
    }
    return true;
}
} // namespace navshift
