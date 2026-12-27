#pragma once

#include "controls.h"
#include <algorithm>

namespace navshift {

// The mode badge is independent of the timers for the expanded help.
constexpr const wchar_t* ModeBadgeLabel(Mode mode) {
    return mode == Mode::app ? L"APP" : mode == Mode::game ? L"GAME" : nullptr;
}

// Preview collects only the proposed Game outputs. Keep brief pulses visible
// after release, including duplicates separated by a neutral report.
class GamePreview {
  public:
    bool Update(const Actions& actions, std::uint64_t now);
    std::wstring Text() const;

  private:
    std::string previous_;
    std::array<std::string, 3> history_;
    std::uint64_t until_ = 0;
};

// Opacity belongs to the hints alone. Menus, scan targets and the precision
// pointer are interactive and must not fade with the surrounding help.
struct HintOpacity {
    float status = 0, guide = 0;
    bool operator==(const HintOpacity&) const = default;
};

class HudHints {
  public:
    void ModeChanged(Mode mode, std::uint64_t now) {
        *this = {};
        status_until_ = now + (mode == Mode::off ? 800 : 1500);
        if (mode == Mode::app)
            guide_until_ = now + 2000;
    }

    void ScanFinished(std::uint64_t now) { status_until_ = now + 1000; }
    void Error(std::uint64_t now) { status_until_ = now + 3000; }

    void ShowHelp(std::uint64_t now) { guide_until_ = help_until_ = now + 3000; }

    HintOpacity At(std::uint64_t now, bool scanning = false) const {
        return {scanning ? 1.F : Alpha(std::max(status_until_, help_until_), now), Alpha(guide_until_, now)};
    }

  private:
    static constexpr std::uint64_t fade_ms = 150;
    static float Alpha(std::uint64_t until, std::uint64_t now) {
        if (now >= until)
            return 0;
        return until - now >= fade_ms ? 1.F : static_cast<float>(until - now) / fade_ms;
    }
    std::uint64_t status_until_ = 0, guide_until_ = 0, help_until_ = 0;
};

} // namespace navshift
