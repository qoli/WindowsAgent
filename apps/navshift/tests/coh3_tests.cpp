#include "controls.h"

#include <fstream>
#include <iostream>
#include <sstream>

#define CHECK(expr)                                                                                               \
    do {                                                                                                          \
        if (!(expr)) {                                                                                            \
            std::cerr << __LINE__ << " failed: " #expr "\n";                                                      \
            return 1;                                                                                             \
        }                                                                                                         \
    } while (false)

int main() {
    using namespace navshift;
    Controls c;
    std::wstring error;
    std::uint64_t now = 100;
    PixelRect bounds{0, 0, 2560, 1440};
    PixelPoint cursor{970, 620};
    auto tick = [&](std::uint32_t buttons = 0, int delta = 16, float lx = 0, float ry = 0) {
        auto action = c.Tick({true, buttons, 0, ry, lx, 0}, now += delta, cursor, bounds);
        if (action.target)
            cursor = *action.target;
        return action;
    };
    c.SetMode(Mode::game);
    tick();
    CHECK(tick(controller_y).held == std::vector<int>{'A'});
    tick();
    std::ifstream profile("profiles/RelicCoH3.exe.ini");
    CHECK(profile && ReadProfile(profile, &c.game, &error) && c.game.coh3);
    std::istringstream bad("Adapter=Unknown");
    CHECK(!ReadProfile(bad, &c.game, &error) && c.game.coh3);
    GameShortcutGuard guard;
    for (auto [direction, digit] : {std::pair{controller_dpad_right, '2'}, {controller_dpad_down, '3'}}) {
        auto group = tick(direction);
        CHECK(group.held == std::vector<int>{digit});
        CHECK(guard.Filter(group, true) && group.held.empty());
        auto held = tick(direction);
        CHECK(!guard.Filter(held, false) && held.held.empty());
        auto released = tick();
        CHECK(!guard.Filter(released, false));
        auto retry = tick(direction);
        CHECK(!guard.Filter(retry, false) && retry.held == std::vector<int>{digit});
        tick();
    }
    auto drag = tick(rt | controller_x | controller_dpad_right, 16, 0, -1);
    CHECK(guard.Filter(drag, true) && drag.held == std::vector<int>{mouse_left});
    tick();
    auto open = tick(controller_y);
    CHECK(open.target && !open.scan && open.held.empty() && c.focus() == Coh3Focus::commands);
    CHECK(cursor.x == 2244 && cursor.y == 1215);
    CHECK(!tick(controller_y).target);
    CHECK(tick(controller_dpad_left).held.empty() && cursor.x == 2160);
    CHECK(tick(controller_dpad_down).target && cursor.x == 2244 && cursor.y == 1302);
    CHECK(tick(controller_dpad_right).held.empty() && cursor.x == 2333);
    CHECK(!tick(controller_dpad_right).target);
    CHECK(tick(controller_dpad_right, 360).target && cursor.x == 2422);
    CHECK(tick(controller_dpad_right, 120).target && cursor.x == 2511);
    CHECK(tick(controller_dpad_down).target && cursor.y == 1389);
    CHECK(tick(controller_a).held == std::vector<int>{mouse_left});
    auto hold = tick(controller_a | controller_dpad_up, 400, 1, -1);
    CHECK(!hold.target && !hold.dx && hold.held == std::vector<int>{mouse_left});
    auto up = tick();
    CHECK(up.held.empty() && !up.target);
    CHECK(tick().target && cursor.x == 970 && cursor.y == 620 && c.focus() == Coh3Focus::battlefield);
    CHECK(tick(rt).held == std::vector<int>{mouse_left});
    CHECK(!tick(rt | controller_y).target);
    tick();

    // Windowed 1080p, including the client origin.
    bounds = {100, 60, 2020, 1140};
    CHECK(tick(view | controller_dpad_left).target && cursor.x == 298 && cursor.y == 895);
    CHECK(c.focus() == Coh3Focus::minimap);
    CHECK(tick(controller_dpad_left).held.empty());
    auto aim = tick(0, 16, 1, -1);
    CHECK(aim.dx > 0 && aim.dx < 6 && !aim.wheel && aim.held.empty());
    CHECK(tick(lt).held == std::vector<int>{mouse_right});
    CHECK(!tick().target);
    CHECK(tick().target && cursor.x == 970 && cursor.y == 620);
    CHECK(tick(controller_y).target && cursor.x == 1783 && cursor.y == 971);
    CHECK(tick(ls).target && c.focus() == Coh3Focus::battlefield);
    CHECK(tick(ls).held.empty());
    tick();
    CHECK(tick(controller_y).target);
    auto cancel = tick(controller_b);
    CHECK(cancel.held.empty() && cancel.target && cursor.x == 970 && cursor.y == 620);
    CHECK(tick(controller_b).held.empty());
    tick();

    for (auto [button, key] :
         {std::pair{controller_dpad_up, 0xbc}, {controller_dpad_down, 0xbe}, {controller_dpad_right, int('M')}}) {
        tick(view);
        CHECK(tick(view | button).held == std::vector<int>{key});
        CHECK(tick(button).held == std::vector<int>{key});
        CHECK(tick().held.empty());
        CHECK(tick(view | button).held == std::vector<int>{key});
        CHECK(tick(view).held.empty());
        CHECK(!tick().view_help);
    }
    CHECK(tick(controller_x | controller_dpad_up).held == (std::vector<int>{game_control, '1'}));
    tick();
    CHECK(tick(view, 16, 0, -1).wheel == 1);
    tick();
    tick(view);
    CHECK(tick().view_help);
    tick(controller_y);
    tick(view | menu);
    CHECK(c.panel() == Panel::modes && c.focus() == Coh3Focus::battlefield);
    c.SetMode(Mode::game);
    tick();
    tick(controller_y);
    tick(rt);
    CHECK(c.Tick({}, now, cursor, bounds).held.empty() && c.focus() == Coh3Focus::battlefield);
    CHECK(!tick(rt).target && tick(rt).held.empty());
    c.SetMode(Mode::app);
    tick();
    CHECK(tick(controller_y).scan && c.focus() == Coh3Focus::battlefield);
    c.SetMode(Mode::off);
    tick();
    CHECK(!tick(controller_y).target);
    std::cout << "coh3_tests passed\n";
}
