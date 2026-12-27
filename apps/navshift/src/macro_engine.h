#pragma once

#include "game_mapping.h"

namespace navshift {
struct Actions;

// The foreground profile is immutable for a run. A frame is the union of all owners'
// desired outputs, so one macro finishing cannot release another macro's modifier.
class MacroEngine {
  public:
    void Tick(const GameProfile& profile, ControllerState pad, std::uint64_t now, Actions& out,
              bool win_down = false);
    void Reset();
    void Suspend(const GameProfile& profile, const ControllerState& pad);
    std::string Status() const;
    std::size_t ActiveLayer() const { return layer_; }

  private:
    struct Source {
        const Trigger* trigger = nullptr;
        int prefix = no_button;
        bool down = false, fired = false, pending = false;
        std::uint64_t since = 0, deadline = 0;
        Outputs held;
    };
    struct Run {
        const Binding* binding = nullptr;
        std::size_t step = 0;
        unsigned iteration = 0;
        std::uint64_t due = 0;
        bool executing = false, until_release = false;
        Outputs held;
        PadOutput axes;
    };
    void Start(int button, const Binding& binding, bool down, std::uint64_t now);
    void Advance(Run& run, std::uint64_t now, Actions& out);
    void Resolve(int button, std::uint32_t buttons, std::uint64_t now);
    const Trigger* Find(int button, std::uint32_t buttons, int& prefix) const;
    void Clear();

    std::shared_ptr<const GameMapping> mapping_;
    std::array<Source, game_buttons.size()> sources_{};
    std::array<Run, game_buttons.size()> runs_{};
    std::vector<std::size_t> cycle_positions_;
    std::uint32_t previous_ = 0;
    std::size_t layer_ = 0;
    bool cancelled_ = false;
};
} // namespace navshift
