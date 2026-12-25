#include "controls.h"

#include <algorithm>
#include <charconv>
#include <cmath>
#include <map>
#include <set>
#include <string_view>
#include <utility>

namespace navshift {
namespace {
constexpr std::uint32_t bindings[]{controller_dpad_up,
                                   controller_dpad_right,
                                   controller_dpad_down,
                                   controller_dpad_left,
                                   controller_a,
                                   controller_b,
                                   controller_x,
                                   controller_y,
                                   rb,
                                   lt,
                                   rt,
                                   ls,
                                   rs};

int KeyCode(const std::string& value) {
    if (value.size() == 1 && ((value[0] >= 'A' && value[0] <= 'Z') || (value[0] >= '0' && value[0] <= '9')))
        return value[0];
    static const std::map<std::string, int> names{{"LeftMouse", mouse_left},
                                                  {"RightMouse", mouse_right},
                                                  {"Shift", shift},
                                                  {"Ctrl", control},
                                                  {"Esc", escape},
                                                  {"Space", space},
                                                  {"Tab", tab},
                                                  {"Enter", enter},
                                                  {"Left", arrow_left},
                                                  {"Right", arrow_right},
                                                  {"Up", arrow_up},
                                                  {"Down", arrow_down},
                                                  {"None", 0}};
    auto found = names.find(value);
    if (found != names.end())
        return found->second;
    for (int i = 1; i <= 12; ++i)
        if (value == "F" + std::to_string(i))
            return 111 + i;
    return -1;
}

std::string_view Trim(std::string_view text) {
    const auto begin = text.find_first_not_of(" \t\r");
    if (begin == text.npos)
        return {};
    return text.substr(begin, text.find_last_not_of(" \t\r") - begin + 1);
}

bool ParseChord(std::string_view value, std::vector<int>& keys) {
    keys.clear();
    if (value == "None")
        return true;
    for (;;) {
        const auto plus = value.find('+');
        const auto token = Trim(value.substr(0, plus));
        const int key = token == "Alt" ? alt : token == "Win" ? win_key : KeyCode(std::string(token));
        const bool modifier = key == control || key == shift || key == alt || key == win_key;
        if (key <= mouse_right || std::find(keys.begin(), keys.end(), key) != keys.end())
            return false;
        // A modifier can be a standalone shortcut, e.g. Win, or precede one ordinary key.
        if (plus == value.npos && modifier && !keys.empty())
            return false;
        if (plus != value.npos && !modifier)
            return false;
        keys.push_back(key);
        if (plus == value.npos)
            return true;
        value.remove_prefix(plus + 1);
    }
}

PixelRect PrecisionArea(PixelPoint cursor, PixelRect screen) {
    const long w = std::max(1L, (screen.right - screen.left) / 3);
    const long h = std::max(1L, (screen.bottom - screen.top) / 3);
    const long left = std::clamp(cursor.x - w / 2, screen.left, screen.right - w);
    const long top = std::clamp(cursor.y - h / 2, screen.top, screen.bottom - h);
    return {left, top, left + w, top + h};
}
} // namespace

bool ReadAppShortcuts(std::istream& input, AppShortcuts* shortcuts, std::wstring* error) {
    AppShortcuts next;
    std::set<std::string> used;
    int number = 0;
    for (std::string line; std::getline(input, line);) {
        ++number;
        if (number == 1 && line.starts_with("\xef\xbb\xbf"))
            line.erase(0, 3);
        const auto text = Trim(line);
        if (text.empty() || text.front() == '#' || text.front() == ';')
            continue;
        const auto split = text.find('=');
        const std::string key(Trim(text.substr(0, split)));
        auto* keys = key == "TaskSwitcher" ? &next.task_switcher : key == "StartMenu" ? &next.start_menu : nullptr;
        if (split == text.npos || !keys || !used.insert(key).second ||
            !ParseChord(Trim(text.substr(split + 1)), *keys)) {
            *error = L"Invalid app.ini, line " + std::to_wstring(number);
            return false;
        }
    }
    if (input.bad()) {
        *error = L"Cannot read app.ini";
        return false;
    }
    *shortcuts = std::move(next);
    error->clear();
    return true;
}

bool ReadProfile(std::istream& input, GameProfile* profile, std::wstring* error) {
    static const std::array<std::string, 17> names{"Up", "Right",   "Down",     "Left",  "A",      "B",
                                                   "X",  "Y",       "RB",       "LT",    "RT",     "LS",
                                                   "RS", "PanLeft", "PanRight", "PanUp", "PanDown"};
    GameProfile next = *profile;
    std::set<std::string> used;
    int number = 0;
    for (std::string line; std::getline(input, line);) {
        ++number;
        if (!line.empty() && line.back() == '\r')
            line.pop_back();
        if (line.empty() || line[0] == '#')
            continue;
        *error = L"Invalid game profile, line " + std::to_wstring(number);
        auto pos = line.find('=');
        if (pos == std::string::npos)
            return false;
        auto key = line.substr(0, pos), value = line.substr(pos + 1);
        if (!used.insert(key).second)
            return false;
        if (key == "Adapter") {
            if (value != "CoH3" && value != "None")
                return false;
            next.coh3 = value == "CoH3";
        } else if (key == "Speed") {
            const auto end = value.data() + value.size();
            const auto [ptr, ec] = std::from_chars(value.data(), end, next.speed);
            if (ptr != end || ec != std::errc{} || next.speed < 10 || next.speed > 400)
                return false;
        } else {
            auto it = std::find(names.begin(), names.end(), key);
            const int code = KeyCode(value);
            if (it == names.end() || code < 0)
                return false;
            next.keys[static_cast<std::size_t>(it - names.begin())] = code;
        }
    }
    if (input.bad()) {
        *error = L"Game profile read failed";
        return false;
    }
    *profile = next;
    error->clear();
    return true;
}

bool GameShortcutGuard::Filter(Actions& actions, bool windows_key_down) {
    const auto keyboard = [](int code) { return code > mouse_right; };
    if (!actions.tap && !actions.text && !std::any_of(actions.held.begin(), actions.held.end(), keyboard)) {
        blocked_ = false;
        return false;
    }
    if (!windows_key_down && !blocked_)
        return false;
    // Do not replay a held command when Win comes up. Preserve any ongoing mouse drag.
    std::erase_if(actions.held, keyboard);
    actions.tap = actions.text = 0;
    const bool notify = !blocked_;
    blocked_ = true;
    return notify;
}

void Controls::Reset() {
    Rearm();
    panel_ = Panel::none;
    precision.reset();
    x_ = y_ = 0;
    last_tick_ = next_move_ = lb_start_ = last_tap_ = next_scroll_ = 0;
}

void Controls::SetMode(Mode mode) {
    Reset();
    mode_ = mode;
}

void Controls::OpenKeyboard() {
    Reset();
    panel_ = Panel::keyboard;
    choice_ = mode_ == Mode::game ? 0 : keyboard_columns;
    upper_ = false;
}

Keycap Controls::KeyboardKey(int index) const {
    static const Keycap actions[] = {
        {L"Esc", escape},     {L"Enter", enter},  {L"Space", space}, {L"Tab", tab},      {L"Bksp", backspace},
        {L"Del", delete_key}, {L"←", arrow_left}, {L"↑", arrow_up},  {L"↓", arrow_down}, {L"→", arrow_right}};
    static const Keycap navigation[] = {{L"Home", home_key},  {L"End", end_key},    {L"PgUp", page_up},
                                        {L"PgDn", page_down}, {L"Ins", insert_key}, {L"Ctrl", control},
                                        {L"Alt", alt},        {L"Shift", shift}};
    if (index < 0 || index >= keyboard_columns * keyboard_rows)
        return {};
    if (index < keyboard_columns)
        return actions[index];
    if (index >= 72)
        return navigation[index - 72];
    if (index >= 60)
        return {L"F" + std::to_wstring(index - 59), 112 + index - 60};

    // Each printable key has a Unicode glyph for text fields and a US physical
    // key for games. The last three cells duplicate common symbols.
    constexpr wchar_t lower[] = L"1234567890qwertyuiopasdfghjkl;zxcvbnm,./`-=\\'[]@:_";
    constexpr wchar_t upper[] = L"!@#$%^&*()QWERTYUIOPASDFGHJKL:ZXCVBNM<>?~_+|\"{}'[]";
    static_assert(std::size(lower) == 51 && std::size(upper) == 51);
    const int position = index - keyboard_columns;
    const wchar_t ch = upper_ ? upper[position] : lower[position];
    const auto key = position < 47 ? lower[position] : (upper_ ? L"'[]" : L"2;-")[position - 47];
    const bool shifted = position < 47 ? upper_ : !upper_;
    int code = key;
    if (key >= 'a' && key <= 'z')
        code = key - 'a' + 'A';
    else if (key < '0' || key > '9') {
        constexpr std::wstring_view punctuation = L";,./`-=\\'[]";
        constexpr int oem[] = {0xba, 0xbc, 0xbe, 0xbf, 0xc0, 0xbd, 0xbb, 0xdc, 0xde, 0xdb, 0xdd};
        code = oem[punctuation.find(key)];
    }
    return {std::wstring(1, ch), code, shifted, ch};
}

void Controls::MovePointer(ControllerState pad, double dt, PixelRect screen, double scale, Actions& out) {
    const double speed = scale * std::max(1200., (screen.right - screen.left) * 0.72);
    auto displacement = [&](float value, double& fraction) {
        fraction += value * std::abs(value) * speed * dt;
        auto pixels = static_cast<long>(fraction);
        fraction -= pixels;
        return pixels;
    };
    out.dx = displacement(pad.left_x, x_);
    out.dy = displacement(pad.left_y, y_);
}

Actions Controls::Tick(ControllerState pad, std::uint64_t now, PixelPoint cursor, PixelRect screen,
                       bool tray_open) {
    Actions out;
    if (!pad.connected) {
        Reset();
        return out;
    }
    const auto buttons = pad.buttons;
    if (blocked_) {
        blocked_ = buttons != 0 || pad.left_x != 0 || pad.left_y != 0 || pad.right_x != 0 || pad.right_y != 0;
        last_tick_ = now;
        return out;
    }
    const auto previous = last_;
    const bool holding_a = (last_ & buttons & controller_a) != 0;
    const auto pressed = buttons & ~last_;
    const auto released = last_ & ~buttons;
    last_ = buttons;
    const double dt = static_cast<double>(std::min<std::uint64_t>(now - last_tick_, 50)) / 1000.;
    last_tick_ = now;
    const auto dpad = buttons & 15U;
    const bool move = dpad && ((pressed & 15U) || now >= next_move_);
    if (move)
        next_move_ = now + ((pressed & 15U) ? 350 : 115);
    if (tray_open) {
        if (pressed & (controller_b | lt))
            out.tap = escape;
        else if (pressed & (controller_a | rt | ls))
            out.tap = enter;
        else if (move && (dpad & (controller_dpad_up | controller_dpad_down)))
            out.tap = (dpad & controller_dpad_up) ? arrow_up : arrow_down;
        else if (mode_ != Mode::off)
            MovePointer(pad, dt, screen, 1., out);
        return out;
    }
    if ((buttons & (view | menu)) == (view | menu) && (pressed & (view | menu))) {
        bool open = panel_ == Panel::none;
        Reset();
        if (open) {
            panel_ = Panel::modes;
            choice_ = static_cast<int>(mode_);
        }
        out.invalidate = true;
        return out;
    }
    if (mode_ == Mode::off && panel_ == Panel::none)
        return out;
    if (panel_ != Panel::none) {
        if (pressed & controller_b) {
            Reset();
            return out;
        }
        const bool modes = panel_ == Panel::modes;
        const int total = modes ? 5 : keyboard_rows * keyboard_columns;
        const int step = modes ? 1 : keyboard_columns;
        if (move && (modes || !holding_a)) {
            int delta = (dpad & 1) ? -step : (dpad & 2) ? step : (dpad & 4) ? -1 : 1;
            choice_ = (choice_ + delta + total) % total;
        }
        if (modes) {
            if (pressed & controller_a) {
                if (choice_ < 3)
                    SetMode(static_cast<Mode>(choice_));
                else if (choice_ == 3 && mode_ != Mode::off) {
                    OpenKeyboard();
                } else if (choice_ == 4)
                    out.quit = true;
            }
        } else {
            // Use key-down/up across frames so games can poll the key or require a hold.
            if (released & (ls | rb)) {
                Reset();
            } else if (buttons & ls)
                out.held = {escape};
            else if (buttons & rb)
                out.held = {enter};
            else if (buttons & controller_y)
                out.held = {space};
            else if (buttons & controller_x)
                out.held = {backspace};
            else {
                if ((pressed & lb) && !holding_a)
                    upper_ = !upper_;
                if (buttons & controller_a) {
                    const auto key = KeyboardKey(choice_);
                    if (key.text && mode_ == Mode::app) {
                        if (pressed & controller_a)
                            out.text = key.text;
                    } else {
                        if (key.shifted)
                            out.held.push_back(shift);
                        out.held.push_back(key.code);
                    }
                }
            }
        }
        return out;
    }
    // Commit a solo View tap on release, after ruling out the menu chord and zoom.
    if (pressed & view)
        view_pending_ = true;
    if ((buttons & ~view) || (mode_ == Mode::game && std::abs(pad.right_y) > .2F))
        view_pending_ = false;
    if (released & view) {
        out.view_help = view_pending_;
        view_pending_ = false;
    }
    if (mode_ == Mode::app) {
        // Wait for Menu release so either order of View + Menu still opens the mode panel.
        if (pressed & menu)
            menu_pending_ = previous == 0;
        if ((buttons & ~menu) || pad.left_x || pad.left_y || pad.right_x || pad.right_y)
            menu_pending_ = false;
        if ((released & menu) && menu_pending_) {
            menu_pending_ = false;
            out.app_shortcut = AppShortcut::start_menu;
            out.invalidate = true;
            return out;
        }
        if (buttons == (view | rb) && (pressed & rb)) {
            Reset(); // Consume both buttons through release, including RB's browser Back.
            out.app_shortcut = AppShortcut::task_switcher;
            out.invalidate = true;
            return out;
        }
    }
    if ((pressed & lb) && focus() == Coh3Focus::battlefield) {
        lb_start_ = now;
        if (last_tap_ && now - last_tap_ <= 300) {
            last_tap_ = lb_start_ = 0;
            out.center = true;
            x_ = y_ = 0;
        }
    }
    if (released & lb) {
        last_tap_ = lb_start_ && now - lb_start_ < 180 ? now : 0;
        precision.reset();
        lb_start_ = 0;
    }
    if (lb_start_ && now - lb_start_ >= 180 && !precision)
        precision = PrecisionArea(cursor, screen);
    const bool fine = precision || focus() != Coh3Focus::battlefield;
    const double scale = (mode_ == Mode::game ? game.speed / 100. : 1.) * (fine ? 0.2 : 1.);
    MovePointer(pad, dt, screen, scale, out);
    auto hold = [&](int key) {
        if (mode_ == Mode::game && game.coh3 && key == control)
            key = game_control;
        if (key && std::find(out.held.begin(), out.held.end(), key) == out.held.end())
            out.held.push_back(key);
    };
    if (mode_ == Mode::game) {
        if (game.coh3 && TickCoh3(buttons, previous, move, cursor, screen, out))
            return out;
        if (buttons & view) {
            if (std::abs(pad.right_y) > .2F && now >= next_scroll_) {
                out.wheel = pad.right_y < 0 ? 1 : -1;
                next_scroll_ = now + 120;
            }
            return out;
        }
        // Modifiers precede number keys and mouse-down for group assignment and additive selection.
        for (bool modifier : {true, false}) {
            for (std::size_t i = 0; i < std::size(bindings); ++i) {
                const int k = game.keys[i];
                if ((buttons & bindings[i]) && modifier == (k == control || k == shift))
                    hold(k);
            }
        }
        if (pad.right_x < -.4F)
            hold(game.keys[13]);
        if (pad.right_x > .4F)
            hold(game.keys[14]);
        if (pad.right_y < -.4F)
            hold(game.keys[15]);
        if (pad.right_y > .4F)
            hold(game.keys[16]);
    } else {
        if (pressed & controller_x) {
            OpenKeyboard();
            out.invalidate = true;
            return out;
        }
        if (buttons & (controller_a | rt | ls))
            hold(mouse_left);
        if (buttons & (controller_b | lt))
            hold(mouse_right);
        if (pressed & rb)
            out.tap = browser_back;
        if (pressed & rs)
            out.tap = browser_forward;
        if (std::abs(pad.right_y) > .2F) {
            if (now >= next_scroll_) {
                out.wheel = pad.right_y < 0 ? 1 : -1;
                next_scroll_ = now + static_cast<unsigned>(220 - 175 * std::abs(pad.right_y));
            }
        } else
            next_scroll_ = 0;
        if (std::abs(pad.right_x) > .6F)
            hold(pad.right_x < 0 ? arrow_left : arrow_right);
        if (move && !precision)
            out.direction = (dpad & 1)   ? Direction::up
                            : (dpad & 2) ? Direction::down
                            : (dpad & 4) ? Direction::left
                                         : Direction::right;
        out.scan = (pressed & controller_y) != 0;
        out.invalidate = out.wheel || out.tap;
    }
    return out;
}
} // namespace navshift
