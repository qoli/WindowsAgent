#pragma once

#define DIRECTINPUT_VERSION 0x0800
#include <windows.h>
#include <dinput.h>

#include <cstdint>
#include <memory>
#include <string>

namespace navshift {

enum ControllerButton : std::uint16_t {
    controller_dpad_up = 1U << 0U,
    controller_dpad_down = 1U << 1U,
    controller_dpad_left = 1U << 2U,
    controller_dpad_right = 1U << 3U,
    controller_a = 1U << 4U,
    controller_b = 1U << 5U,
    controller_y = 1U << 6U,
};

struct ControllerState {
    bool connected = false;
    std::uint16_t buttons = 0;
    float right_x = 0.0F;
    float right_y = 0.0F;
};

class ControllerInput final {
public:
    static std::unique_ptr<ControllerInput> Create(HWND window, std::wstring* error);
    ~ControllerInput();

    ControllerInput(const ControllerInput&) = delete;
    ControllerInput& operator=(const ControllerInput&) = delete;

    bool Poll(ControllerState* state, std::wstring* error);
    [[nodiscard]] const std::wstring& ProductName() const;

private:
    ControllerInput(IDirectInput8W* direct_input, IDirectInputDevice8W* device, std::wstring product_name);

    IDirectInput8W* direct_input_ = nullptr;
    IDirectInputDevice8W* device_ = nullptr;
    std::wstring product_name_;
};

}  // namespace navshift

