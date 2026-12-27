#include "game_mapping.h"

#include <algorithm>
#include <charconv>
#include <set>
#include <utility>

namespace navshift {
namespace {
const std::map<std::string_view, int> common_keys{{"LeftMouse", mouse_left},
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
const std::map<std::string_view, int> game_keys{
    {"Alt", alt},        {"Backspace", backspace}, {"Delete", delete_key}, {"Insert", insert_key},
    {"Home", home_key},  {"End", end_key},         {"PageUp", page_up},    {"PageDown", page_down},
    {"Comma", 0xbc},     {"Period", 0xbe},         {"Minus", 0xbd},        {"Plus", 0xbb},
    {"Slash", 0xbf},     {"Semicolon", 0xba},      {"Quote", 0xde},        {"Backtick", 0xc0},
    {"Backslash", 0xdc}, {"LeftBracket", 0xdb},    {"RightBracket", 0xdd}, {"MiddleMouse", mouse_middle}};
} // namespace

std::string KeyName(int key) {
    if (key == game_control)
        key = control;
    if ((key >= 'A' && key <= 'Z') || (key >= '0' && key <= '9'))
        return std::string(1, static_cast<char>(key));
    if (key >= 112 && key <= 123)
        return "F" + std::to_string(key - 111);
    switch (key) {
    case mouse_left:
        return "Mouse.Left";
    case mouse_right:
        return "Mouse.Right";
    case mouse_middle:
        return "Mouse.Middle";
    case mouse_x1:
        return "Mouse.X1";
    case mouse_x2:
        return "Mouse.X2";
    }
    for (const auto* table : {&common_keys, &game_keys})
        for (const auto& [name, code] : *table)
            if (key == code)
                return std::string(name);
    return "VK " + std::to_string(key);
}

int KeyCode(std::string_view value) {
    if (value.size() == 1 && ((value[0] >= 'A' && value[0] <= 'Z') || (value[0] >= '0' && value[0] <= '9')))
        return value[0];
    auto found = common_keys.find(value);
    if (found != common_keys.end())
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

namespace {
using Text = std::string_view;

struct Field {
    unsigned line = 0;
    std::string key, value;
};

struct Section {
    unsigned line = 0;
    std::string name;
    std::vector<Field> fields;
};

bool Identifier(Text name) {
    return !name.empty() && name.size() <= 32 &&
           name.find_first_not_of("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_") ==
               Text::npos;
}

template <class T> bool Number(Text text, T& result, int low, int high) {
    int n = 0;
    const auto end = text.data() + text.size();
    auto [ptr, ec] = std::from_chars(text.data(), end, n);
    if (ec != std::errc{} || ptr != end || n < low || n > high)
        return false;
    result = static_cast<T>(n);
    return true;
}

// Split only top-level separators. Empty fields, unbalanced or nested calls are invalid.
std::vector<Text> Split(Text value, char separator) {
    std::vector<Text> parts;
    bool inside = false;
    std::size_t first = 0;
    for (std::size_t i = 0; i < value.size(); ++i) {
        if (value[i] == '(') {
            if (inside)
                return {};
            inside = true;
        } else if (value[i] == ')') {
            if (!inside)
                return {};
            inside = false;
        } else if (!inside && value[i] == separator) {
            parts.push_back(Trim(value.substr(first, i - first)));
            first = i + 1;
        }
    }
    parts.push_back(Trim(value.substr(first)));
    if (inside || std::find(parts.begin(), parts.end(), Text{}) != parts.end())
        return {};
    return parts;
}

Text Argument(Text value, Text call) {
    if (value.starts_with(call) && value.size() > call.size() + 2 && value[call.size()] == '(' &&
        value.back() == ')')
        return Trim(value.substr(call.size() + 1, value.size() - call.size() - 2));
    return {};
}

int Button(Text name) {
    if (name == "DPadUp" || name == "DPadDown" || name == "DPadLeft" || name == "DPadRight")
        name.remove_prefix(4);
    auto pos = std::find(game_buttons.begin(), game_buttons.end(), name);
    return pos == game_buttons.end() ? no_button : static_cast<int>(pos - game_buttons.begin());
}

std::uint32_t PadBit(Text name) {
    if (name == "View")
        return view;
    if (name == "Menu")
        return menu;
    const int idx = Button(name);
    return idx >= 0 && (idx < 13 || idx == lb_index) ? game_bits[idx] : 0;
}

int MouseCode(Text name) {
    if (name == "Left" || name == "LeftMouse")
        return mouse_left;
    if (name == "Right" || name == "RightMouse")
        return mouse_right;
    if (name == "Middle" || name == "MiddleMouse")
        return mouse_middle;
    if (name == "X1")
        return mouse_x1;
    if (name == "X2")
        return mouse_x2;
    return -1;
}

int GameKey(Text name) {
    if (name.starts_with("Mouse."))
        return MouseCode(name.substr(6));
    const bool keyboard = name.starts_with("Keyboard.");
    if (keyboard)
        name.remove_prefix(9);
    auto it = game_keys.find(name);
    const int key = it == game_keys.end() ? KeyCode(name) : it->second;
    return keyboard && IsMouseButton(key) ? -1 : key;
}

bool Opposing(std::uint32_t buttons) {
    return (buttons & 3U) == 3U || (buttons & 12U) == 12U;
}

bool ParseOutputs(Text value, Outputs& outputs, Text device = {}) {
    const auto parts = Split(value, '+');
    if (parts.empty() || parts.size() > 8)
        return false;
    for (Text item : parts) {
        if (device == "Pad" || (device.empty() && item.starts_with("Pad."))) {
            const auto bit = PadBit(device.empty() ? item.substr(4) : item);
            if (!bit || (outputs.buttons & bit))
                return false;
            outputs.buttons |= bit;
        } else {
            const int key = device == "Click" ? MouseCode(item) : GameKey(item);
            if (key <= 0 || (device == "Key" && IsMouseButton(key)) ||
                std::find(outputs.keys.begin(), outputs.keys.end(), key) != outputs.keys.end())
                return false;
            outputs.keys.push_back(key);
        }
    }
    return !Opposing(outputs.buttons);
}

bool ParseStep(Text value, unsigned pulse_ms, MacroStep& step) {
    auto open = value.find('(');
    if (open == Text::npos || !value.ends_with(')'))
        return false;
    const auto op = Trim(value.substr(0, open));
    const auto args = Split(value.substr(open + 1, value.size() - open - 2), ',');
    if (args.empty())
        return false;
    using Op = MacroStep::Op;
    if (op == "Wait")
        return args.size() == 1 && Number(args[0], step.ms, 1, 60000);
    if (op == "Move") {
        step.op = Op::move;
        return args.size() == 2 && Number(args[0], step.x, -32767, 32767) &&
               Number(args[1], step.y, -32767, 32767);
    }
    if (op == "Wheel") {
        step.op = Op::wheel;
        return args.size() == 1 && Number(args[0], step.y, -120, 120) && step.y;
    }
    if (op == "Trigger") {
        if (args.size() != 3 || (args[0] != "Left" && args[0] != "Right"))
            return false;
        step.op = Op::trigger;
        step.outputs.buttons = args[0] == "Left" ? lt : rt;
        return Number(args[1], step.x, 1, 255) && Number(args[2], step.ms, 1, 60000);
    }
    if (op == "Stick") {
        if (args.size() != 4 || (args[0] != "Left" && args[0] != "Right"))
            return false;
        step.op = args[0] == "Left" ? Op::left_stick : Op::right_stick;
        return Number(args[1], step.x, -32768, 32767) && Number(args[2], step.y, -32768, 32767) &&
               Number(args[3], step.ms, 1, 60000);
    }
    if (op == "Down" || op == "Up") {
        step.op = op == "Down" ? Op::down : Op::up;
        return args.size() == 1 && ParseOutputs(args[0], step.outputs);
    }
    if (op != "Tap" && op != "Key" && op != "Click" && op != "Pad")
        return false;
    step.op = Op::pulse;
    step.ms = pulse_ms;
    return ParseOutputs(args[0], step.outputs, op == "Tap" ? Text{} : op) &&
           (args.size() == 1 || (args.size() == 2 && Number(args[1], step.ms, 1, 60000)));
}

// Every invocation must be self-contained. A sequence cannot release a key it
// doesn't own, pulse over its own held key, or leave an output down at the end.
bool Balanced(const std::vector<MacroStep>& steps) {
    std::set<int> keys;
    std::uint32_t buttons = 0;
    for (const auto& step : steps) {
        const bool up = step.op == MacroStep::Op::up;
        const auto& output = step.outputs;
        if (up ? (buttons & output.buttons) != output.buttons
               : ((buttons & output.buttons) || Opposing(buttons | output.buttons)))
            return false;
        for (int key : output.keys) {
            if (up != keys.contains(key))
                return false;
            if (up)
                keys.erase(key);
            else if (step.op == MacroStep::Op::down)
                keys.insert(key);
        }
        if (up)
            buttons &= ~output.buttons;
        else if (step.op == MacroStep::Op::down)
            buttons |= output.buttons;
    }
    return keys.empty() && !buttons;
}

class ProfileCompiler {
  public:
    ProfileCompiler(const GameProfile& base, std::wstring& error, ProfileScope scope)
        : profile_(base), error_(error), scope_(scope) {}

    bool Read(std::istream& input, GameProfile& result) {
        std::vector<Section> sections(1);
        unsigned line_no = 0;
        std::size_t bytes = 0;
        std::set<std::string> sections_seen, settings;
        for (std::string line; std::getline(input, line);) {
            ++line_no;
            bytes += line.size() + 1;
            if (bytes > 256 * 1024 || line.size() > 16384 || line_no > 4096)
                return Fail(line_no, L"profile too large");
            if (line_no == 1 && line.starts_with("\xef\xbb\xbf"))
                line.erase(0, 3);
            const auto text = Trim(line);
            if (text.empty() || text.front() == '#' || text.front() == ';')
                continue;
            if (text.front() == '[' && text.back() == ']') {
                const std::string name(Trim(text.substr(1, text.size() - 2)));
                if (scope_ == ProfileScope::defaults)
                    return Fail(line_no, L"sections need an EXE profile");
                if (!sections_seen.insert(name).second)
                    return Fail(line_no, L"duplicate section");
                if (name.starts_with("Macro.") && Identifier(name.substr(6))) {
                    if (macros_.size() >= 128)
                        return Fail(line_no, L"too many macros");
                    macros_[name.substr(6)] = sections.size();
                } else if (name.starts_with("Layer.") && Identifier(name.substr(6))) {
                    if (map_.layers.size() >= 17 || name.substr(6) == "Game")
                        return Fail(line_no, L"invalid layer");
                    layers_[name.substr(6)] = map_.layers.size();
                    layer_lines_[name.substr(6)] = line_no;
                    map_.layers.push_back({name.substr(6), {}});
                } else if (name != "Gamepad" && name != "Bindings" && name != "Game") {
                    return Fail(line_no, L"unknown section");
                }
                sections.push_back({line_no, name, {}});
                continue;
            }
            const auto pos = text.find('=');
            if (pos == text.npos || Trim(text.substr(0, pos)).empty() || Trim(text.substr(pos + 1)).empty())
                return Fail(line_no, L"expected name=value");
            Field field{line_no, std::string(Trim(text.substr(0, pos))),
                        std::string(Trim(text.substr(pos + 1)))};
            if (sections.back().name.empty() || sections.back().name == "Game") {
                auto& key = field.key;
                auto& value = field.value;
                if (!settings.insert(key).second)
                    return Fail(line_no, L"duplicate setting");
                if (key == "Speed") {
                    if (!Number(value, profile_.speed, 10, 400))
                        return Fail(line_no, L"invalid speed");
                    continue;
                }
                if (key == "Adapter") {
                    if (value != "None" && value != "CoH3")
                        return Fail(line_no, L"invalid adapter");
                    profile_.coh3 = value == "CoH3";
                    continue;
                }
                if (scope_ == ProfileScope::executable) {
                    if (key == "DoublePressMs" || key == "LongPressMs" || key == "PulseMs") {
                        auto& ms = key == "DoublePressMs" ? map_.double_ms
                                   : key == "LongPressMs" ? map_.long_ms
                                                          : map_.pulse_ms;
                        if (!Number(value, ms, 1, 5000))
                            return Fail(line_no, L"invalid timing");
                        continue;
                    }
                    if (key == "LeftStick" || key == "RightStick") {
                        const bool left = key == "LeftStick";
                        auto& route = left ? map_.left_stick : map_.right_stick;
                        if (value == "Pad." + key)
                            route = StickRoute::pad;
                        else if (value == "Pointer")
                            route = StickRoute::pointer;
                        else if (left && value == "WASD")
                            route = StickRoute::wasd;
                        else if (!left && value == "Pan")
                            route = StickRoute::pan;
                        else if (value == "None")
                            route = StickRoute::disabled;
                        else
                            return Fail(line_no, L"invalid stick route");
                        stick_line_ = line_no;
                        custom_ = true;
                        continue;
                    }
                }
            }
            sections.back().fields.push_back(std::move(field));
        }
        if (input.bad() || (input.fail() && !input.eof()))
            return Fail(line_no, L"read failed");
        for (const auto& [name, idx] : macros_) {
            if (!Compile(name, sections, sections[idx].line))
                return false;
        }
        for (const auto& section : sections) {
            if (section.name.starts_with("Macro."))
                continue;
            const auto layer = section.name.starts_with("Layer.") ? layers_.at(section.name.substr(6)) : 0;
            for (const auto& field : section.fields) {
                if (!Bind(field, layer))
                    return false;
                const auto button = Button(field.key);
                if (!section.name.empty() || button == no_button || button == lb_index ||
                    KeyCode(field.value) < 0)
                    custom_ = true;
            }
        }
        if (!Validate())
            return false;
        profile_.mapping.reset();
        if (scope_ == ProfileScope::executable && (custom_ || map_.virtual_pad))
            profile_.mapping = std::make_shared<GameMapping>(std::move(map_));
        result = std::move(profile_);
        error_.clear();
        return true;
    }

  private:
    bool Fail(unsigned line, const wchar_t* reason) {
        error_ = L"Line " + std::to_wstring(line) + L" / " + reason;
        return false;
    }

    bool Compile(const std::string& name, const std::vector<Section>& sections, unsigned line) {
        if (compiled_.contains(name))
            return true;
        if (!macros_.contains(name))
            return Fail(line, L"unknown macro");
        if (path_.size() >= 8 || !path_.insert(name).second)
            return Fail(line, L"macro cycle or depth");
        const auto& section = sections[macros_.at(name)];
        MacroProgram program;
        program.name = name;
        const Field* steps = nullptr;
        std::set<std::string> seen;
        for (const auto& field : section.fields) {
            if (!seen.insert(field.key).second)
                return Fail(field.line, L"duplicate macro option");
            if (field.key == "Steps") {
                steps = &field;
            } else if (field.key == "Repeat") {
                if (field.value == "WhileHeld")
                    program.repeat = MacroProgram::Repeat::held;
                else if (field.value == "Toggle")
                    program.repeat = MacroProgram::Repeat::toggle;
                else if (!Number(field.value, program.count, 1, 1000))
                    return Fail(field.line, L"invalid repeat");
            } else if (field.key == "Interval") {
                if (!Number(field.value, program.interval, 0, 60000))
                    return Fail(field.line, L"invalid interval");
            } else {
                return Fail(field.line, L"unknown macro option");
            }
        }
        if (!steps)
            return Fail(section.line, L"missing steps");
        const auto items = Split(steps->value, ',');
        if (items.empty())
            return Fail(steps->line, L"invalid steps");
        unsigned depth = 1;
        for (auto item : items) {
            if (auto arg = Argument(item, "Call"); !arg.empty()) {
                std::string ref(arg);
                if (!Compile(ref, sections, steps->line))
                    return false;
                depth = std::max(depth, depth_.at(ref) + 1);
                if (depth > 8)
                    return Fail(steps->line, L"macro nesting limit");
                const auto& child = map_.programs[compiled_.at(ref)];
                if (child.repeat != MacroProgram::Repeat::finite || child.count != 1 || child.interval)
                    return Fail(steps->line, L"Call needs a single pass");
                if (program.steps.size() + child.steps.size() > 256)
                    return Fail(steps->line, L"macro too long");
                program.steps.insert(program.steps.end(), child.steps.begin(), child.steps.end());
            } else {
                MacroStep step;
                if (!ParseStep(item, map_.pulse_ms, step))
                    return Fail(steps->line, L"invalid macro step");
                program.steps.push_back(std::move(step));
            }
            if (program.steps.size() > 256)
                return Fail(steps->line, L"macro too long");
        }
        if (!Balanced(program.steps))
            return Fail(steps->line, L"unbalanced macro keys");
        std::uint64_t duration = 0;
        for (const auto& step : program.steps)
            duration += step.ms;
        if ((duration + program.interval) * program.count > 3'600'000)
            return Fail(steps->line, L"macro duration limit");
        path_.erase(name);
        depth_[name] = depth;
        compiled_[name] = map_.programs.size();
        map_.programs.push_back(std::move(program));
        return true;
    }

    bool Bind(const Field& field, std::size_t layer) {
        Text key = field.key;
        if (key.starts_with("Gamepad."))
            key.remove_prefix(8);
        Gesture gesture = Gesture::press;
        if (auto pos = key.find('.'); pos != Text::npos) {
            auto suffix = key.substr(pos + 1);
            if (suffix == "Tap")
                gesture = Gesture::tap;
            else if (suffix == "Long")
                gesture = Gesture::long_press;
            else if (suffix == "Double")
                gesture = Gesture::double_press;
            else if (suffix == "Release")
                gesture = Gesture::release;
            else if (suffix != "Press")
                return Fail(field.line, L"invalid gesture");
            key = key.substr(0, pos);
        }
        const auto parts = Split(key, '+');
        if (parts.empty() || parts.size() > 2)
            return Fail(field.line, L"invalid trigger");
        const int prefix = parts.size() == 2 ? Button(parts[0]) : no_button;
        const int button = Button(parts.back());
        if (button == no_button || button == prefix || (parts.size() == 2 && prefix == no_button))
            return Fail(field.line, L"unknown or reserved button");
        const Text value = field.value;
        const int code = KeyCode(value);
        if (scope_ == ProfileScope::defaults) {
            if (code < 0 || button >= lb_index || field.key != game_buttons[button])
                return Fail(field.line, L"use an EXE profile");
            profile_.keys[button] = code;
            return true;
        }

        if (profile_.coh3 && (button == 7 || prefix == 7) &&
            (value != "None" || layer || prefix != no_button || gesture != Gesture::press))
            return Fail(field.line, L"Y belongs to CoH3");
        for (auto input : {button, prefix}) {
            if (map_.right_stick != StickRoute::pan && input >= pan_index && input < lb_index)
                return Fail(field.line, L"Pan directions need RightStick=Pan");
            if (map_.left_stick != StickRoute::wasd && input >= move_index)
                return Fail(field.line, L"Move directions need LeftStick=WASD");
        }
        if (button == lb_index && layer)
            return Fail(field.line, L"LB is a base control");
        map_.custom_lb |= button == lb_index || prefix == lb_index;
        if (prefix != no_button)
            map_.prefixes |= game_bits[prefix];
        auto& trigger = map_.layers[layer].triggers[{prefix, button}];
        if (trigger.Has(gesture))
            return Fail(field.line, L"duplicate binding");
        auto& binding = trigger.actions[static_cast<std::size_t>(gesture)];
        binding.label = value;
        using Kind = Binding::Kind;
        auto macro = value.starts_with("Macro.") ? value.substr(6) : Argument(value, "Macro");
        if (!macro.empty()) {
            auto found = compiled_.find(std::string(macro));
            if (found == compiled_.end())
                return Fail(field.line, L"unknown macro");
            binding.kind = Kind::macro;
            binding.index = found->second;
            const auto& program = map_.programs[binding.index];
            if (program.repeat == MacroProgram::Repeat::held &&
                (gesture == Gesture::tap || gesture == Gesture::release))
                return Fail(field.line, L"WhileHeld needs a down gesture");
            for (const auto& step : program.steps) {
                if (step.outputs.buttons || step.op == MacroStep::Op::left_stick ||
                    step.op == MacroStep::Op::right_stick)
                    map_.virtual_pad = true;
            }
            binding.label = program.name;
        } else if (auto name = Argument(value, "HoldLayer"); !name.empty()) {
            auto found = layers_.find(std::string(name));
            if (found == layers_.end() || layer || prefix != no_button || gesture != Gesture::press)
                return Fail(field.line, L"unknown or nested layer");
            binding.kind = Kind::layer;
            binding.index = found->second;
            binding.label = name;
        } else if (auto choices = Argument(value, "Cycle"); !choices.empty()) {
            const auto parts = Split(choices, ',');
            if (parts.size() < 2 || parts.size() > 16)
                return Fail(field.line, L"Cycle needs 2 to 16 outputs");
            std::vector<Binding> sequence;
            for (auto part : parts) {
                Binding choice;
                choice.kind = Kind::hold;
                if (!ParseOutputs(part, choice.outputs))
                    return Fail(field.line, L"invalid Cycle output");
                map_.virtual_pad |= choice.outputs.buttons != 0;
                sequence.push_back(std::move(choice));
            }
            binding.kind = Kind::cycle;
            binding.index = map_.cycles.size();
            map_.cycles.push_back(std::move(sequence));
        } else if (auto turbo = Argument(value, "Turbo"); !turbo.empty()) {
            const auto args = Split(turbo, ',');
            MacroProgram program;
            MacroStep step;
            step.op = MacroStep::Op::pulse;
            if (args.size() != 3 || !ParseOutputs(args[0], step.outputs) ||
                !Number(args[1], step.ms, 1, 60000) || !Number(args[2], program.interval, 1, 60000) ||
                gesture == Gesture::tap || gesture == Gesture::release)
                return Fail(field.line, L"expected Turbo(output,on,off)");
            map_.virtual_pad |= step.outputs.buttons != 0;
            program.name = "Turbo";
            program.repeat = MacroProgram::Repeat::held;
            program.steps.push_back(std::move(step));
            binding.kind = Kind::macro;
            binding.index = map_.programs.size();
            binding.label = "Turbo " + std::string(args[0]);
            map_.programs.push_back(std::move(program));
        } else if (value == "Cancel") {
            binding.kind = Kind::cancel;
        } else if (value != "None") {
            const auto toggled = Argument(value, "Toggle");
            binding.kind = toggled.empty() ? Kind::hold : Kind::toggle;
            if (!ParseOutputs(toggled.empty() ? value : toggled, binding.outputs))
                return Fail(field.line, L"invalid output");
            map_.virtual_pad |= binding.outputs.buttons != 0;
        }
        if (trigger.Has(Gesture::press) && trigger.Timed())
            return Fail(field.line, L"use Tap instead of Press");
        if (trigger.Has(Gesture::release) &&
            (trigger.Timed() || trigger.Get(Gesture::press).kind == Kind::layer ||
             trigger.Get(Gesture::press).kind == Kind::toggle))
            return Fail(field.line, L"conflicting release");
        if (!layer && prefix == no_button && button < lb_index) {
            const auto& press = trigger.Get(Gesture::press);
            profile_.keys[button] =
                press.kind == Kind::hold && press.outputs.keys.size() == 1 && !press.outputs.buttons
                    ? press.outputs.keys.front()
                    : 0;
        }
        lines_[{layer, {prefix, button}}] = field.line;
        return true;
    }

    bool Validate() {
        map_.virtual_pad |= map_.left_stick == StickRoute::pad || map_.right_stick == StickRoute::pad;
        if (profile_.coh3 && (map_.right_stick != StickRoute::pan || map_.left_stick != StickRoute::pointer))
            return Fail(stick_line_, L"CoH3 uses both sticks");
        if (map_.left_stick == StickRoute::pointer && map_.right_stick == StickRoute::pointer)
            return Fail(stick_line_, L"only one stick may control the pointer");
        map_.guide.resize(map_.layers.size());
        auto route_name = [](StickRoute route) {
            switch (route) {
            case StickRoute::pointer:
                return L"Pointer";
            case StickRoute::pan:
                return L"Pan";
            case StickRoute::wasd:
                return L"WASD";
            case StickRoute::pad:
                return L"Xbox";
            case StickRoute::disabled:
                return L"Off";
            }
            return L"";
        };
        if (map_.left_stick != StickRoute::pointer || map_.right_stick != StickRoute::pan) {
            map_.guide[0].emplace_back(L"Left stick", route_name(map_.left_stick));
            map_.guide[0].emplace_back(L"Right stick", route_name(map_.right_stick));
        }
        std::uint32_t layer_keys = 0;
        for (const auto& [buttons, trigger] : map_.layers[0].triggers)
            if (trigger.Get(Gesture::press).kind == Binding::Kind::layer)
                layer_keys |= game_bits[buttons.second];
        for (const auto& [name, layer] : layers_) {
            bool bound = false;
            for (const auto& [buttons, trigger] : map_.layers[0].triggers) {
                const auto& binding = trigger.Get(Gesture::press);
                if (binding.kind == Binding::Kind::layer && binding.index == layer)
                    bound = true;
            }
            if (!bound || map_.layers[layer].triggers.empty())
                return Fail(layer_lines_.at(name), L"empty or unbound layer");
        }
        for (std::size_t i = 0; i < map_.layers.size(); ++i) {
            const auto& layer = map_.layers[i];
            for (const auto& [buttons, trigger] : layer.triggers) {
                const auto [prefix, button] = buttons;
                const auto line = lines_.at({i, buttons});
                if ((map_.prefixes & game_bits[button]) || (i && (layer_keys & game_bits[button])))
                    return Fail(line, L"button already a modifier");
                std::string source;
                if (prefix != no_button)
                    source = std::string(game_buttons[prefix]) + "+";
                source += game_buttons[button];
                constexpr const char* suffix[]{"", " tap", " hold", " twice", " up"};
                for (std::size_t j = 0; j < trigger.actions.size(); ++j) {
                    const auto& binding = trigger.actions[j];
                    if (binding.kind == Binding::Kind::none)
                        continue;
                    const auto caption = source + suffix[j];
                    map_.guide[i].emplace_back(std::wstring(caption.begin(), caption.end()),
                                               std::wstring(binding.label.begin(), binding.label.end()));
                }
            }
        }
        return true;
    }

    GameProfile profile_;
    std::wstring& error_;
    ProfileScope scope_;
    GameMapping map_;
    bool custom_ = false;
    unsigned stick_line_ = 0;
    std::map<std::string, std::size_t> macros_, compiled_, layers_;
    std::map<std::string, unsigned> depth_, layer_lines_;
    std::set<std::string> path_;
    std::map<std::pair<std::size_t, std::pair<int, int>>, unsigned> lines_;
};
} // namespace

bool ReadProfile(std::istream& input, GameProfile* profile, std::wstring* error, ProfileScope scope) {
    return ProfileCompiler(*profile, *error, scope).Read(input, *profile);
}

} // namespace navshift
