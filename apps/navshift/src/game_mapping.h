#pragma once

#include "pad.h"

#include <array>
#include <istream>
#include <map>
#include <memory>
#include <string>
#include <string_view>
#include <vector>

namespace navshift {

enum Key : int {
    mouse_left = 1,
    mouse_right = 2,
    mouse_middle = 4,
    mouse_x1 = 5,
    mouse_x2 = 6,
    backspace = 8,
    tab = 9,
    enter = 13,
    shift = 16,
    control = 17,
    alt = 18,
    escape = 27,
    space = 32,
    page_up = 33,
    page_down,
    end_key,
    home_key,
    arrow_left = 37,
    arrow_up,
    arrow_right,
    arrow_down,
    insert_key = 45,
    delete_key,
    win_key = 91,
    browser_back = 166,
    browser_forward = 167,
    game_control = 0x10000 // Logical Ctrl. Keep distinct through release, even after focus changes.
};

constexpr bool IsMouseButton(int key) {
    return key == mouse_left || key == mouse_right || (key >= mouse_middle && key <= mouse_x2);
}

constexpr bool IsModifier(int key) {
    return key == control || key == shift || key == alt || key == game_control;
}

// Digital controls use the original profile order. View and Menu always belong to Navshift.
inline constexpr std::array<std::string_view, 22> game_buttons{
    "Up",      "Right", "Down",     "Left",      "A",      "B",       "X",        "Y",
    "RB",      "LT",    "RT",       "LS",        "RS",     "PanLeft", "PanRight", "PanUp",
    "PanDown", "LB",    "MoveLeft", "MoveRight", "MoveUp", "MoveDown"};
inline constexpr std::array<std::uint32_t, game_buttons.size()> game_bits{controller_dpad_up,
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
                                                                          rs,
                                                                          1U << 18,
                                                                          1U << 19,
                                                                          1U << 20,
                                                                          1U << 21,
                                                                          lb,
                                                                          1U << 22,
                                                                          1U << 23,
                                                                          1U << 24,
                                                                          1U << 25};
inline constexpr int pan_index = 13;
inline constexpr int lb_index = 17;
inline constexpr int move_index = 18;
inline constexpr int no_button = -1;
enum class StickRoute { pointer, pan, wasd, pad, disabled };

struct PadOutput {
    std::uint32_t buttons = 0;                        // ControllerButton, including the two trigger bits
    int lx = 0, ly = 0, rx = 0, ry = 0;               // signed XInput units, positive Y up
    std::uint8_t left_trigger = 0, right_trigger = 0; // digital LT/RT bits take precedence
    bool operator==(const PadOutput&) const = default;
};

struct Outputs {
    std::vector<int> keys;
    std::uint32_t buttons = 0;
    bool empty() const { return keys.empty() && !buttons; }
};

struct MacroStep {
    enum class Op { pulse, down, up, wait, move, wheel, left_stick, right_stick, trigger };
    Op op = Op::wait;
    Outputs outputs;
    int x = 0, y = 0;
    unsigned ms = 0;
};

struct MacroProgram {
    std::string name;
    std::vector<MacroStep> steps;
    enum class Repeat { finite, held, toggle };
    Repeat repeat = Repeat::finite;
    unsigned count = 1;
    unsigned interval = 0; // quiet time after a complete iteration
};

struct Binding {
    enum class Kind { none, hold, macro, toggle, layer, cancel, cycle };
    Kind kind = Kind::none;
    Outputs outputs;
    std::size_t index = 0;
    std::string label;
};

enum class Gesture { press, tap, long_press, double_press, release, count };

struct Trigger {
    std::array<Binding, static_cast<std::size_t>(Gesture::count)> actions{};
    const Binding& Get(Gesture gesture) const { return actions[static_cast<std::size_t>(gesture)]; }
    bool Has(Gesture gesture) const { return !Get(gesture).label.empty(); }
    bool Timed() const { return Has(Gesture::tap) || Has(Gesture::long_press) || Has(Gesture::double_press); }
};

struct GameLayer {
    std::string name;
    std::map<std::pair<int, int>, Trigger> triggers; // (prefix or no_button, button)
};

struct GameMapping {
    unsigned long_ms = 350, double_ms = 250, pulse_ms = 48;
    StickRoute left_stick = StickRoute::pointer, right_stick = StickRoute::pan;
    bool virtual_pad = false, custom_lb = false;
    std::uint32_t prefixes = 0;
    std::vector<GameLayer> layers{{"Game", {}}};
    std::vector<MacroProgram> programs;
    std::vector<std::vector<Binding>> cycles;
    using Guide = std::vector<std::pair<std::wstring, std::wstring>>;
    std::vector<Guide> guide;
};

struct GameProfile {
    std::array<int, 17> keys{'1',     '2',        '3',         '4',         mouse_left, mouse_right,
                             control, 'A',        shift,       mouse_right, mouse_left, escape,
                             space,   arrow_left, arrow_right, arrow_up,    arrow_down};
    int speed = 100;
    bool coh3 = false;
    std::shared_ptr<const GameMapping> mapping;
    bool UsesPad() const { return mapping && mapping->virtual_pad; }
    bool CustomLB() const { return mapping && mapping->custom_lb; }
};

enum class ProfileScope { executable, defaults };
bool ReadProfile(std::istream& input, GameProfile* profile, std::wstring* error,
                 ProfileScope scope = ProfileScope::executable);
int KeyCode(std::string_view value);
std::string KeyName(int key);
std::string_view Trim(std::string_view text);

} // namespace navshift
