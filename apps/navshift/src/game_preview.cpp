#include "hud_hints.h"

namespace navshift {
namespace {
std::string Describe(const Actions& a) {
    std::string output;
    auto append = [&](const std::string& label) {
        if (!output.empty())
            output += " + ";
        output += label;
    };
    for (int key : a.held)
        append(KeyName(key));
    if (a.tap)
        append(KeyName(a.tap));
    for (std::size_t i = 0; i < game_bits.size(); ++i)
        if (a.pad.buttons & game_bits[i])
            append("Pad." + std::string(game_buttons[i]));
    if (a.pad.buttons & menu)
        append("Pad.Menu");
    if (a.pad.buttons & view)
        append("Pad.View");
    if (a.pad.left_trigger && !(a.pad.buttons & lt))
        append("Pad.LT");
    if (a.pad.right_trigger && !(a.pad.buttons & rt))
        append("Pad.RT");
    if (a.pad.lx || a.pad.ly)
        append("Pad.LeftStick");
    if (a.pad.rx || a.pad.ry)
        append("Pad.RightStick");
    if (a.wheel)
        append("Wheel " + std::to_string(a.wheel));
    if (a.dx || a.dy)
        append("Move");
    return output;
}
} // namespace

bool GamePreview::Update(const Actions& actions, std::uint64_t now) {
    const auto output = Describe(actions);
    if (output.empty()) {
        previous_.clear();
        if (!until_ || now < until_)
            return false;
        history_ = {};
        until_ = 0;
        return true;
    }
    if (until_ && now >= until_)
        history_ = {};
    until_ = now + 1800;
    if (output == previous_ && !history_.back().empty())
        return false;
    std::rotate(history_.begin(), history_.begin() + 1, history_.end());
    history_.back() = previous_ = output;
    return true;
}

std::wstring GamePreview::Text() const {
    std::wstring text = L"PREVIEW";
    bool first = true;
    for (const auto& label : history_) {
        if (label.empty())
            continue;
        text += first ? L"    " : L"   →   ";
        text.append(label.begin(), label.end());
        first = false;
    }
    return text;
}
} // namespace navshift
