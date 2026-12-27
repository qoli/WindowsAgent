#pragma once

#define DIRECTINPUT_VERSION 0x0800
#include <windows.h>
#include <dinput.h>

#include "pad.h"
#include <memory>
#include <string>

namespace navshift {

enum class Provider { automatic, xbox, ultimate, sony };

class ControllerInput final {
  public:
    static std::unique_ptr<ControllerInput> Create(HWND window, Provider provider, int xbox_slot,
                                                   std::wstring* error, bool exclusive = false);
    ~ControllerInput();

    ControllerInput(const ControllerInput&) = delete;
    ControllerInput& operator=(const ControllerInput&) = delete;

    bool Poll(ControllerState* state, std::wstring* error);
    int XboxSlot() const { return slot_; }
    [[nodiscard]] const std::wstring& ProductName() const;

  private:
    ControllerInput(IDirectInput8W* direct_input, IDirectInputDevice8W* device, std::wstring product_name);

    bool ultimate_ = false;
    int slot_ = -1;
    bool automatic_ = true;
    IDirectInput8W* direct_input_ = nullptr;
    IDirectInputDevice8W* device_ = nullptr;
    std::wstring product_name_;
};

} // namespace navshift
