#pragma once

#include "hud_scene.h"

#include <windows.h>

#include <chrono>
#include <memory>
#include <optional>
#include <string>

namespace navshift {

struct HudOptions {
    bool allow_capture = false;
    bool demo = false;
    std::optional<std::chrono::milliseconds> duration;
    std::wstring log_file;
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

}  // namespace navshift

