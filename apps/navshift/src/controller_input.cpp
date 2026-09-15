#include "controller_input.h"

#include <algorithm>
#include <cmath>
#include <utility>
#include <vector>

namespace navshift {
namespace {

constexpr WORD kSonyVendorId = 0x054c;
constexpr float kStickDeadzone = 0.18F;

struct DeviceCandidate {
    GUID instance_guid;
    std::wstring product_name;
};

BOOL CALLBACK CollectSonyController(const DIDEVICEINSTANCEW* instance, VOID* context_value) {
    auto* candidates = static_cast<std::vector<DeviceCandidate>*>(context_value);
    const WORD vendor_id = LOWORD(instance->guidProduct.Data1);
    if (vendor_id == kSonyVendorId) {
        candidates->push_back(DeviceCandidate{instance->guidInstance, instance->tszProductName});
    }
    return DIENUM_CONTINUE;
}

float NormalizeAxis(LONG value) {
    const float raw = value < 0 ? static_cast<float>(value) / 32768.0F : static_cast<float>(value) / 32767.0F;
    const float magnitude = std::abs(raw);
    if (magnitude <= kStickDeadzone) {
        return 0.0F;
    }
    const float scaled = std::min(1.0F, (magnitude - kStickDeadzone) / (1.0F - kStickDeadzone));
    return std::copysign(scaled, raw);
}

bool SetAxisRange(IDirectInputDevice8W* device, DWORD offset, std::wstring* error) {
    DIPROPRANGE range{};
    range.diph.dwSize = sizeof(range);
    range.diph.dwHeaderSize = sizeof(range.diph);
    range.diph.dwObj = offset;
    range.diph.dwHow = DIPH_BYOFFSET;
    range.lMin = -32768;
    range.lMax = 32767;
    const HRESULT result = device->SetProperty(DIPROP_RANGE, &range.diph);
    if (FAILED(result)) {
        *error = L"DirectInput failed to configure DualSense axis range: " + std::to_wstring(result);
        return false;
    }
    return true;
}

std::uint16_t DecodeButtons(const DIJOYSTATE2& native_state) {
    std::uint16_t buttons = 0;
    if ((native_state.rgbButtons[1] & 0x80U) != 0) {
        buttons |= controller_a;
    }
    if ((native_state.rgbButtons[2] & 0x80U) != 0) {
        buttons |= controller_b;
    }
    if ((native_state.rgbButtons[3] & 0x80U) != 0) {
        buttons |= controller_y;
    }
    const DWORD pov = native_state.rgdwPOV[0];
    if (LOWORD(pov) == 0xffffU) {
        return buttons;
    }
    if (pov >= 31500U || pov <= 4500U) {
        buttons |= controller_dpad_up;
    }
    if (pov >= 4500U && pov <= 13500U) {
        buttons |= controller_dpad_right;
    }
    if (pov >= 13500U && pov <= 22500U) {
        buttons |= controller_dpad_down;
    }
    if (pov >= 22500U && pov <= 31500U) {
        buttons |= controller_dpad_left;
    }
    return buttons;
}

}  // namespace

ControllerInput::ControllerInput(IDirectInput8W* direct_input, IDirectInputDevice8W* device, std::wstring product_name)
    : direct_input_(direct_input), device_(device), product_name_(std::move(product_name)) {}

ControllerInput::~ControllerInput() {
    if (device_ != nullptr) {
        device_->Unacquire();
        device_->Release();
    }
    if (direct_input_ != nullptr) {
        direct_input_->Release();
    }
}

std::unique_ptr<ControllerInput> ControllerInput::Create(HWND window, std::wstring* error) {
    if (window == nullptr) {
        *error = L"DirectInput requires the owning HUD window";
        return nullptr;
    }
    IDirectInput8W* direct_input = nullptr;
    HRESULT result = DirectInput8Create(
        GetModuleHandleW(nullptr), DIRECTINPUT_VERSION, IID_IDirectInput8W,
        reinterpret_cast<void**>(&direct_input), nullptr);
    if (FAILED(result)) {
        *error = L"DirectInput8Create failed: " + std::to_wstring(result);
        return nullptr;
    }
    std::vector<DeviceCandidate> candidates;
    result = direct_input->EnumDevices(DI8DEVCLASS_GAMECTRL, CollectSonyController, &candidates, DIEDFL_ATTACHEDONLY);
    if (FAILED(result)) {
        *error = L"DirectInput controller enumeration failed: " + std::to_wstring(result);
        direct_input->Release();
        return nullptr;
    }
    if (candidates.empty()) {
        *error = L"no attached Sony DualSense or DualShock controller is visible through DirectInput";
        direct_input->Release();
        return nullptr;
    }
    if (candidates.size() != 1) {
        *error = L"multiple attached Sony controllers are ambiguous; exactly one is required for HUD acceptance";
        direct_input->Release();
        return nullptr;
    }

    IDirectInputDevice8W* device = nullptr;
    result = direct_input->CreateDevice(candidates[0].instance_guid, &device, nullptr);
    if (FAILED(result)) {
        *error = L"DirectInput failed to open the Sony controller: " + std::to_wstring(result);
        direct_input->Release();
        return nullptr;
    }
    result = device->SetDataFormat(&c_dfDIJoystick2);
    if (FAILED(result)) {
        *error = L"DirectInput failed to select DIJOYSTATE2: " + std::to_wstring(result);
        device->Release();
        direct_input->Release();
        return nullptr;
    }
    result = device->SetCooperativeLevel(window, DISCL_BACKGROUND | DISCL_NONEXCLUSIVE);
    if (FAILED(result)) {
        *error = L"DirectInput failed to configure background nonexclusive input: " + std::to_wstring(result);
        device->Release();
        direct_input->Release();
        return nullptr;
    }
    if (!SetAxisRange(device, DIJOFS_Z, error) || !SetAxisRange(device, DIJOFS_RZ, error)) {
        device->Release();
        direct_input->Release();
        return nullptr;
    }
    result = device->Acquire();
    if (FAILED(result)) {
        *error = L"DirectInput failed to acquire the Sony controller: " + std::to_wstring(result);
        device->Release();
        direct_input->Release();
        return nullptr;
    }
    return std::unique_ptr<ControllerInput>(
        new ControllerInput(direct_input, device, std::move(candidates[0].product_name)));
}

bool ControllerInput::Poll(ControllerState* state, std::wstring* error) {
    if (state == nullptr) {
        *error = L"controller state output is required";
        return false;
    }
    HRESULT result = device_->Poll();
    if (result == DIERR_INPUTLOST || result == DIERR_NOTACQUIRED) {
        result = device_->Acquire();
        if (FAILED(result)) {
            *state = ControllerState{};
            return true;
        }
        result = device_->Poll();
    }
    if (FAILED(result)) {
        *error = L"DirectInput controller poll failed: " + std::to_wstring(result);
        return false;
    }
    DIJOYSTATE2 native_state{};
    result = device_->GetDeviceState(sizeof(native_state), &native_state);
    if (result == DIERR_INPUTLOST || result == DIERR_NOTACQUIRED) {
        *state = ControllerState{};
        return true;
    }
    if (FAILED(result)) {
        *error = L"DirectInput controller state read failed: " + std::to_wstring(result);
        return false;
    }
    state->connected = true;
    state->buttons = DecodeButtons(native_state);
    state->right_x = NormalizeAxis(native_state.lZ);
    state->right_y = NormalizeAxis(native_state.lRz);
    return true;
}

const std::wstring& ControllerInput::ProductName() const {
    return product_name_;
}

}  // namespace navshift

