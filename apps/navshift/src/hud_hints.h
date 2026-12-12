#pragma once

#include "controls.h"

namespace navshift {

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

    void ViewHeld(bool held, std::uint64_t now) {
        // Wait for the second button of View + Menu, or a zoom gesture.
        if (held) {
            if (!view_start_)
                view_start_ = now;
        } else {
            if (ShowingHelp(now)) {
                guide_until_ = now + fade_ms;
                status_until_ = now + fade_ms;
            }
            view_start_.reset();
        }
    }

    HintOpacity At(std::uint64_t now, bool scanning = false) const {
        const bool help = ShowingHelp(now);
        return {(help || scanning) ? 1.F : Alpha(status_until_, now), help ? 1.F : Alpha(guide_until_, now)};
    }

  private:
    static constexpr std::uint64_t fade_ms = 150;
    static float Alpha(std::uint64_t until, std::uint64_t now) {
        if (now >= until)
            return 0;
        return until - now >= fade_ms ? 1.F : static_cast<float>(until - now) / fade_ms;
    }
    bool ShowingHelp(std::uint64_t now) const { return view_start_ && now >= *view_start_ + 250; }

    std::uint64_t status_until_ = 0, guide_until_ = 0;
    std::optional<std::uint64_t> view_start_;
};

} // namespace navshift
