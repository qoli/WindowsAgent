#pragma once

#include "hud_scene.h"
#include "controller_input.h"

#include <windows.h>

#include <chrono>
#include <memory>
#include <optional>
#include <string>

namespace navshift {

struct HudOptions {
    bool allow_capture = false;
    bool demo = false;
    bool check = false;
    bool observe = false;
    bool exclusive = false;
    bool start_off = false;
    bool start_game = false;
    Provider provider = Provider::automatic;
    int xbox_slot = -1;
    DWORD test_pad_pid = 0, test_game_pid = 0;
    std::optional<std::chrono::milliseconds> duration;
    std::wstring log_file;
    std::wstring vigem_sha256;
};

class HudWindow final {
  public:
    static std::unique_ptr<HudWindow> Create(HINSTANCE instance, HudOptions options, std::wstring* error);
    ~HudWindow();

    HudWindow(const HudWindow&) = delete;
    HudWindow& operator=(const HudWindow&) = delete;

    bool SetScene(HudScene scene, std::wstring* error);
    int Run();

  private:
    class Impl;
    explicit HudWindow(std::unique_ptr<Impl> implementation);
    std::unique_ptr<Impl> implementation_;
};

} // namespace navshift
