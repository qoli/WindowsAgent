#include "controls.h"
#include "hud_hints.h"
#include "screen_parser.h"

#include <fstream>
#include <iostream>
#include <sstream>
#include <string_view>

#define CHECK(expr)                                                                                               \
    do {                                                                                                          \
        if (!(expr)) {                                                                                            \
            std::cerr << __LINE__ << " failed: " #expr "\n";                                                      \
            return 1;                                                                                             \
        }                                                                                                         \
    } while (false)

int main() {
    using namespace navshift;
    static_assert(std::wstring_view(ModeBadgeLabel(Mode::app)) == L"APP");
    static_assert(std::wstring_view(ModeBadgeLabel(Mode::game)) == L"GAME");
    static_assert(!ModeBadgeLabel(Mode::off));
    {
        std::wstring error;
        std::ifstream game_file("profiles/default.ini");
        GameProfile game;
        game.keys.fill(0);
        game.speed = 0;
        CHECK(game_file && ReadProfile(game_file, &game, &error));
        CHECK(game.keys == GameProfile{}.keys && game.speed == GameProfile{}.speed && !game.coh3);
        std::ifstream app_file("profiles/app.ini");
        AppShortcuts app;
        CHECK(app_file && ReadAppShortcuts(app_file, &app, &error));
        CHECK(app.task_switcher == AppShortcuts{}.task_switcher && app.start_menu == AppShortcuts{}.start_menu);
    }
    for (auto mode : {Mode::app, Mode::game, Mode::off}) {
        Controls tray;
        tray.SetMode(mode);
        tray.game.coh3 = true;
        auto tick = [&](std::uint64_t time, std::uint32_t buttons, float x = 0.f) {
            return tray.Tick({true, buttons, 0, 0, x}, time, {}, {0, 0, 1920, 1080}, true);
        };
        CHECK(!tick(10, controller_a).tap); // Still holding the opening click.
        tick(20, 0);
        CHECK(tick(30, controller_dpad_down).tap == arrow_down);
        CHECK(!tick(40, controller_dpad_down).tap);
        CHECK(tick(380, controller_dpad_down).tap == arrow_down);
        CHECK(tick(390, controller_dpad_up).tap == arrow_up);
        CHECK(tick(400, controller_a).tap == enter);
        CHECK(!tick(410, controller_a).tap);
        CHECK(tick(420, controller_b).tap == escape);
        CHECK(tick(430, rt).tap == enter);
        CHECK(tick(440, lt).tap == escape);
        CHECK(tick(445, ls).tap == enter);
        CHECK(!tick(450, rs).tap);
        auto move = tick(470, controller_x | controller_y | view | menu | rb, 1.f);
        CHECK(move.dx == (mode == Mode::off ? 0 : 27));
        CHECK(!move.tap && !move.scan && move.held.empty() && move.app_shortcut == AppShortcut::none);
        CHECK(tray.panel() == Panel::none && tray.mode() == mode);
        tray.Reset();
        CHECK(tray.Tick({true, controller_a}, 480, {}, {0, 0, 1920, 1080}).held.empty());
    }
    HudHints hints;
    hints.ModeChanged(Mode::app, 100);
    CHECK(hints.At(100).status == 1 && hints.At(1450).status == 1);
    CHECK(hints.At(1525).status == .5F && !hints.At(1600).status);
    CHECK(hints.At(1600).guide == 1 && hints.At(2025).guide == .5F && !hints.At(2100).guide);
    CHECK(hints.At(3000, true).status == 1 && !hints.At(3000, true).guide);
    hints.ScanFinished(3100);
    CHECK(hints.At(4025).status == .5F && !hints.At(4100).status);
    hints.ModeChanged(Mode::game, 5000);
    CHECK(!hints.At(5000).guide && hints.At(6500) == HintOpacity{});
    hints.ShowHelp(7000);
    CHECK(hints.At(7000).guide == 1 && hints.At(9850).status == 1);
    CHECK(hints.At(9925).guide == .5F && hints.At(10000) == HintOpacity{});
    hints.ModeChanged(Mode::app, 10100);
    hints.ShowHelp(11000);
    hints.ShowHelp(12500);
    hints.ScanFinished(12600);
    CHECK(hints.At(14000).status == 1 && hints.At(14000).guide == 1);
    CHECK(hints.At(15425).guide == .5F && hints.At(15500) == HintOpacity{});
    hints.ModeChanged(Mode::off, 16000);
    CHECK(hints.At(16725).status == .5F && hints.At(16800) == HintOpacity{});
    hints.Error(17000);
    CHECK(hints.At(19925).status == .5F && hints.At(20000) == HintOpacity{});
    const auto xbox = DecodeXbox(0x9008, 30, 31, 0, 32767, -32768, -32768);
    CHECK(xbox.buttons == (controller_a | controller_y | controller_dpad_right | rt));
    CHECK(xbox.left_y == -1 && xbox.right_y == 1 && xbox.right_x == -1);
    const auto center = DecodeXbox(0, 0, 0, 7849, -7849, 8689, -8689);
    CHECK(!center.left_x && !center.left_y && !center.right_x && !center.right_y);
    unsigned char raw[24]{};
    raw[0] = raw[2] = raw[4] = raw[10] = raw[11] = 128;
    CHECK(DecodeHid(raw, true) == (controller_a | controller_y | view | menu));
    CHECK(DecodeHid(raw, false) == (controller_x | controller_b | lb | ls | rs));

    std::wstring error;
    UiSnapshot snapshot;
    CHECK(DecodeScan("OK 3 200 100 4 24 .9 0 0 200 100 18 .8 5 5 45 45 2 .7 5 6 45 45 42 .5 60 5 80 45\r\n", 3,
                     200, 100, &snapshot, &error));
    auto targets = BoxedElements(snapshot);
    CHECK(targets.size() == 2 && targets[0].label == L"Button" && targets[1].bounds.right == .4F);
    for (auto invalid : {"OK 4 200 100 0", "OK 3 201 100 0", "OK 3 200 100 0 tail", "OK 3 200 100 1",
                         "OK 3 200 100 1 2 .5 5 5 250 45", "OK 3 200 100 1 1 nan 0 0 1 1",
                         "OK 3 200 100 1 56 .9 1 2 3 4", "ERR invalid model"}) {
        CHECK(!DecodeScan(invalid, 3, 200, 100, &snapshot, &error));
        CHECK(snapshot.elements.size() == 4 && !error.empty());
    }
    CHECK(DecodeScan("OK 7 200 100 0", 7, 200, 100, &snapshot, &error) && snapshot.elements.empty());

    auto scene = MakeDemoScene(0, 1);
    scene.anchored = false;
    scene.pointer_x = .49F;
    scene.pointer_y = .44F;
    CHECK(MoveSelection(scene, Direction::right, 16.F / 9) == 4);
    CHECK(MoveSelection(scene, Direction::left, 16.F / 9) == 3);
    Controls c;
    std::uint64_t now = 100;
    auto tick = [&](std::uint32_t buttons = 0, int delta = 16, float lx = 0, float ry = 0) {
        return c.Tick({true, buttons, 0, ry, lx, 0}, now += delta, {1900, 24}, {0, 0, 1920, 1080});
    };
    CHECK(tick(controller_a).held.empty()); // Require neutral before arming.
    tick();
    CHECK(!tick(view).view_help);
    CHECK(tick().view_help);
    CHECK(!tick().view_help);
    CHECK(tick(menu).app_shortcut == AppShortcut::none);
    CHECK(tick(menu, 600).app_shortcut == AppShortcut::none);
    const auto start = tick();
    CHECK(start.app_shortcut == AppShortcut::start_menu && start.invalidate && !start.view_help);
    CHECK(tick().app_shortcut == AppShortcut::none);
    tick(menu);
    tick(menu | view);
    CHECK(c.panel() == Panel::modes && tick(menu).app_shortcut == AppShortcut::none);
    CHECK(tick().app_shortcut == AppShortcut::none);
    tick(controller_b);
    tick();
    tick(menu);
    tick(menu | controller_a);
    tick(menu);
    CHECK(tick().app_shortcut == AppShortcut::none);
    tick(menu);
    c.Reset(); // A focus change must not deliver a shortcut to the new window.
    CHECK(tick().app_shortcut == AppShortcut::none);
    tick(view);
    const auto picker = tick(view | rb);
    CHECK(picker.app_shortcut == AppShortcut::task_switcher && picker.invalidate &&
          !picker.view_help && !picker.tap && picker.held.empty());
    CHECK(tick(view | rb, 700).app_shortcut == AppShortcut::none);
    CHECK(!tick(rb).tap);
    CHECK(!tick().view_help);
    CHECK(tick(view | rb).app_shortcut == AppShortcut::task_switcher);
    CHECK(!tick(view).view_help);
    CHECK(!tick().view_help);
    CHECK(tick(rb).tap == browser_back);
    CHECK(tick(rb | view).app_shortcut == AppShortcut::none);
    CHECK(!tick().view_help);
    tick(view);
    CHECK(!tick(view | menu).view_help && c.panel() == Panel::modes);
    CHECK(!tick().view_help);
    tick(controller_b);
    tick();
    CHECK(tick(controller_y).scan);
    CHECK(!tick(controller_y).scan);
    CHECK(tick(controller_dpad_right).direction == Direction::right);
    CHECK(!tick(controller_dpad_right).direction);
    CHECK(tick(controller_dpad_right, 360).direction == Direction::right);
    CHECK(tick(controller_a | rt).held == std::vector<int>{mouse_left});
    CHECK(tick(controller_b).held == std::vector<int>{mouse_right});
    CHECK(tick(ls).held == std::vector<int>{mouse_left});
    CHECK(tick(rs).tap == browser_forward);
    auto scroll = tick(0, 20, 1, -1);
    CHECK(scroll.dx > 0 && !scroll.dy && scroll.wheel == 1);
    auto horizontal = c.Tick({true, 0, 1, 0, 0, -1}, now += 16, {}, {0, 0, 1920, 1080});
    CHECK(!horizontal.dx && horizontal.dy < 0 && !horizontal.wheel && horizontal.held == std::vector<int>{arrow_right});
    tick(lb);
    CHECK(tick(lb, 200, 1).dx > 0 && c.precision);
    const auto box = *c.precision;
    CHECK(box.left == 1280 && box.right == 1920 && box.top == 0 && box.bottom == 360);
    CHECK(!tick(lb | controller_dpad_down).direction);
    tick();
    CHECK(!c.precision);
    tick(lb);
    tick();
    CHECK(tick(lb).center);
    tick();
    tick(controller_x);
    tick();
    CHECK(c.panel() == Panel::keyboard && c.KeyboardKey(c.selection()).label == L"1");
    tick(menu);
    CHECK(tick().app_shortcut == AppShortcut::none);
    const auto keyboard_rb = tick(view | rb);
    CHECK(keyboard_rb.app_shortcut == AppShortcut::none && keyboard_rb.held == std::vector<int>{enter});
    tick();
    tick();
    tick(controller_x);
    tick();
    for (int i = 0; i < Controls::keyboard_columns * Controls::keyboard_rows; ++i) {
        const auto key = c.KeyboardKey(i);
        CHECK(!key.label.empty() && key.code > mouse_right);
    }
    CHECK(tick(controller_a).text == '1');
    tick(lb);
    CHECK(tick(controller_a).text == '!');
    CHECK(tick(controller_y).held == std::vector<int>{space});
    CHECK(tick(controller_x).held == std::vector<int>{backspace});
    CHECK(tick(rb).held == std::vector<int>{enter});
    CHECK(tick().held.empty() && c.panel() == Panel::none);
    tick();
    auto open = [&]() {
        if (tick(menu | view).view_help)
            return false;
        tick();
        return c.panel() == Panel::modes && c.WantsGamepad();
    };
    CHECK(open());
    tick(controller_dpad_down);
    CHECK(tick(controller_a).held.empty() && c.mode() == Mode::game);
    CHECK(tick(controller_a).held.empty());
    tick();
    tick(menu);
    CHECK(tick().app_shortcut == AppShortcut::none);
    CHECK(tick(view | rb).app_shortcut == AppShortcut::none);
    tick();
    CHECK(tick(ls).held == std::vector<int>{escape});
    CHECK(tick(rs).held == std::vector<int>{space});
    tick();
    CHECK(open());
    tick(controller_dpad_down);
    tick();
    tick(controller_dpad_down);
    CHECK(tick(controller_a).held.empty() && c.panel() == Panel::keyboard);
    CHECK(c.KeyboardKey(c.selection()).code == escape);
    CHECK(tick(controller_a).held.empty()); // Don't pass the menu confirmation through.
    tick();
    CHECK(tick(controller_a).held == std::vector<int>{escape});
    CHECK(tick(controller_a | controller_dpad_down, 850).held == std::vector<int>{escape});
    CHECK(tick().held.empty());
    tick(controller_dpad_down);
    CHECK(tick(controller_a).held == std::vector<int>{'1'});
    tick();
    tick(lb);
    CHECK(tick(controller_a).held == (std::vector<int>{shift, '1'}));
    CHECK(tick(ls).held == std::vector<int>{escape});
    CHECK(tick().held.empty() && c.panel() == Panel::none && c.mode() == Mode::game);
    tick();
    auto pan = c.Tick({true, 0, -1, 0, 0, 1}, now += 16, {}, {0, 0, 1920, 1080});
    CHECK(!pan.dx && pan.dy > 0 && pan.held == std::vector<int>{arrow_left});
    auto group = tick(controller_x | controller_dpad_up);
    CHECK(group.held == (std::vector<int>{control, '1'}));
    CHECK(tick(rt | rb, 16, .7F, -1).held == (std::vector<int>{shift, mouse_left, arrow_up}));
    CHECK(tick(rt).held == std::vector<int>{mouse_left});
    // A rejected cursor move during a drag must not replay on the next frame.
    c.Reset();
    CHECK(c.mode() == Mode::game && c.WantsGamepad());
    const auto still_down = tick(rt, 16, 1);
    CHECK(!still_down.dx && still_down.held.empty());
    CHECK(!tick(0, 16, 1).dx);
    tick();
    CHECK(tick(rt, 16, 1).dx > 0);
    CHECK(!tick(view).view_help);
    CHECK(tick().view_help);
    tick(view);
    auto zoom = tick(view, 16, 0, 1);
    CHECK(zoom.wheel == -1 && zoom.held.empty() && !zoom.view_help);
    tick(view);
    CHECK(!tick().view_help);
    CHECK(c.Tick({}, now, {0, 0}, {0, 0, 1920, 1080}).held.empty());
    CHECK(tick(rt).held.empty());
    tick();
    CHECK(open());
    tick(controller_dpad_down);
    tick(controller_a);
    tick();
    CHECK(c.mode() == Mode::off && !c.WantsGamepad());
    tick(menu);
    CHECK(tick().app_shortcut == AppShortcut::none);
    CHECK(tick(view | rb).app_shortcut == AppShortcut::none);
    tick();
    CHECK(!tick(view).view_help);
    CHECK(!tick().view_help);
    auto off = tick(controller_a | controller_y | lb, 50, 1, 1);
    CHECK(!off.scan && !off.dx && !off.wheel && !off.center && off.held.empty() && !off.direction);
    tick();
    CHECK(open());
    tick(controller_dpad_up);
    tick();
    tick(controller_dpad_up);
    tick(controller_a);
    CHECK(c.mode() == Mode::app && c.WantsGamepad());
    c.SetMode(Mode::off);
    tick();
    CHECK(open());
    c.Rearm();
    CHECK(tick(controller_a).held.empty() && c.panel()==Panel::modes);
    tick();
    tick(controller_b);
    CHECK(!c.WantsGamepad() && c.panel()==Panel::none);
    std::istringstream profile("A=F2\nPanLeft=A\r\nSpeed=220\n");
    CHECK(ReadProfile(profile, &c.game, &error) && c.game.keys[4] == 113 && c.game.keys[13] == 'A' &&
          c.game.speed == 220);
    for (auto invalid : {"A=LeftMouse\nA=None", "A=left", "Speed=-1", "Speed=45x", "Unknown=R"}) {
        std::istringstream bad(invalid);
        CHECK(!ReadProfile(bad, &c.game, &error) && c.game.keys[4] == 113);
    }
    AppShortcuts shortcuts;
    CHECK(shortcuts.task_switcher == (std::vector<int>{control, alt, tab}));
    CHECK(shortcuts.start_menu == std::vector<int>{win_key});
    std::istringstream remap("\xef\xbb\xbf# Physical keys\r\nTaskSwitcher = Win + Ctrl + Tab\r\nStartMenu=Alt\n");
    CHECK(ReadAppShortcuts(remap, &shortcuts, &error));
    CHECK(shortcuts.task_switcher == (std::vector<int>{win_key, control, tab}));
    CHECK(shortcuts.start_menu == std::vector<int>{alt});
    for (auto invalid : {"TaskSwitcher=Ctrl+Tab\nTaskSwitcher=Alt+Tab", "Unknown=Tab", "StartMenu",
                         "StartMenu=Win+", "StartMenu=Ctrl+Ctrl+Esc", "StartMenu=Ctrl++Tab", "StartMenu=LeftMouse",
                         "StartMenu=Ctrl+None", "StartMenu=Alt+Shift", "StartMenu=A+B", "StartMenu=", "StartMenu=Fn"}) {
        std::istringstream bad(invalid);
        CHECK(!ReadAppShortcuts(bad, &shortcuts, &error) && !error.empty());
        CHECK(shortcuts.start_menu == std::vector<int>{alt});
        CHECK(shortcuts.task_switcher == (std::vector<int>{win_key, control, tab}));
    }
    std::istringstream disabled("TaskSwitcher=None\nStartMenu=Ctrl+Esc");
    CHECK(ReadAppShortcuts(disabled, &shortcuts, &error) && shortcuts.task_switcher.empty());
    CHECK(shortcuts.start_menu == (std::vector<int>{control, escape}));
    std::istringstream edited("TaskSwitcher=Alt+Tab");
    CHECK(ReadAppShortcuts(edited, &shortcuts, &error) && shortcuts.start_menu == std::vector<int>{win_key});
    CHECK(shortcuts.task_switcher == (std::vector<int>{alt, tab}));
    std::cout << "control_tests passed\n";
}
