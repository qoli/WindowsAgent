#pragma once

#include "macro_engine.h"
#include "cursor_geometry.h"

#include <array>
#include <istream>
#include <optional>
#include <vector>

namespace navshift {
enum class Mode { app, game, off };
enum class Panel { none, modes, keyboard };
enum class AppShortcut { none, task_switcher, start_menu };
enum class Coh3Focus { battlefield, commands, minimap };
struct Keycap {
    std::wstring label;
    int code;
    bool shifted = false;
    wchar_t text = 0;
};

struct AppShortcuts {
    std::vector<int> task_switcher{control, alt, tab};
    std::vector<int> start_menu{win_key};
};
bool ReadAppShortcuts(std::istream& input, AppShortcuts* shortcuts, std::wstring* error);

struct Actions {
    PadOutput pad;
    bool macro_blocked = false;
    std::vector<int> held;
    std::optional<Direction> direction;
    std::optional<PixelPoint> target;
    AppShortcut app_shortcut = AppShortcut::none;
    bool scan = false, quit = false, center = false, invalidate = false, view_help = false;
    int wheel = 0;
    int tap = 0;
    wchar_t text = 0;
    long dx = 0, dy = 0;
};

// Game hotkeys must not combine with a Windows key held by another input source.
class GameShortcutGuard {
  public:
    bool Filter(Actions& actions, bool windows_key_down);

  private:
    bool blocked_ = false;
};

class Controls {
  public:
    Actions Tick(ControllerState pad, std::uint64_t now, PixelPoint cursor, PixelRect screen,
                 bool tray_open = false, bool win_down = false);
    void Reset();
    bool WantsGamepad() const { return mode_ != Mode::off || panel_ != Panel::none; }
    void Rearm() {
        macros_.Reset();
        blocked_ = true;
        view_pending_ = false;
        menu_pending_ = false;
        coh3_ = {};
        last_ = 0;
    }
    void SetMode(Mode mode);
    Mode mode() const { return mode_; }
    Panel panel() const { return panel_; }
    Coh3Focus focus() const { return coh3_.focus; }
    int selection() const { return choice_; }
    static constexpr int keyboard_columns = 10, keyboard_rows = 8;
    Keycap KeyboardKey(int index) const;
    bool shifted() const { return upper_; }
    std::optional<PixelRect> precision;
    GameProfile game;
    std::string MacroStatus() const { return macros_.Status(); }
    std::size_t ActiveLayer() const { return macros_.ActiveLayer(); }

  private:
    MacroEngine macros_;
    struct Coh3State {
        Coh3Focus focus = Coh3Focus::battlefield;
        PixelPoint origin{};
        int column = 0, row = 0, mouse = 0;
        bool returning = false;
        std::uint32_t shortcut = 0;
    } coh3_;
    bool TickCoh3(std::uint32_t buttons, std::uint32_t previous, bool move, PixelPoint cursor,
                  PixelRect screen, Actions& out);
    void MovePointer(ControllerState pad, double dt, PixelRect screen, double scale, Actions& out);
    void OpenKeyboard();
    Mode mode_ = Mode::app;
    Panel panel_ = Panel::none;
    int choice_ = 0;
    bool blocked_ = true, upper_ = false, view_pending_ = false, menu_pending_ = false;
    std::uint32_t last_ = 0;
    std::uint64_t last_tick_ = 0, next_move_ = 0, lb_start_ = 0, last_tap_ = 0, next_scroll_ = 0;
    double x_ = 0, y_ = 0;
};
} // namespace navshift
