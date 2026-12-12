#include "controller_input.h"

#include <xinput.h>
#include <algorithm>
#include <cmath>
#include <utility>
#include <vector>

namespace navshift {
namespace {

constexpr WORD kSonyVendorId = 0x054c;

struct DeviceCandidate {
    bool ultimate;
    GUID instance_guid;
    std::wstring product_name;
};

BOOL CALLBACK CollectController(const DIDEVICEINSTANCEW* instance, VOID* context_value) {
    auto* candidates = static_cast<std::vector<DeviceCandidate>*>(context_value);
    const WORD vendor_id = LOWORD(instance->guidProduct.Data1);
    const bool ultimate = vendor_id == 0x2dc8 && HIWORD(instance->guidProduct.Data1) == 0x6012;
    if (ultimate || vendor_id == kSonyVendorId) {
        candidates->push_back(DeviceCandidate{ultimate, instance->guidInstance, instance->tszProductName});
    }
    return DIENUM_CONTINUE;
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
        *error = L"DirectInput failed to configure controller axis range: " + std::to_wstring(result);
        return false;
    }
    return true;
}

std::uint32_t DecodeButtons(const DIJOYSTATE2& native_state, bool ultimate) {
    // HID 2dc8:6012 has extra paddles interleaved with the standard face buttons.
    std::uint32_t buttons = DecodeHid(native_state.rgbButtons, ultimate);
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

} // namespace

ControllerInput::ControllerInput(IDirectInput8W* direct_input, IDirectInputDevice8W* device,
                                 std::wstring product_name)
    : direct_input_(direct_input), device_(device), product_name_(std::move(product_name)) {
}

ControllerInput::~ControllerInput() {
    if (device_ != nullptr) {
        device_->Unacquire();
        device_->Release();
    }
    if (direct_input_ != nullptr) {
        direct_input_->Release();
    }
}

std::unique_ptr<ControllerInput> ControllerInput::Create(HWND window, Provider provider, int xbox_slot,
                                                         std::wstring* error, bool exclusive) {
    if (exclusive && provider != Provider::ultimate) {
        *error = L"Exclusive access requires a routed Ultimate 2";
        return nullptr;
    }
    if (provider == Provider::automatic) {
        XINPUT_STATE sample{};
        for (DWORD index = 0; index < XUSER_MAX_COUNT; ++index) {
            if (XInputGetState(index, &sample) == ERROR_SUCCESS) {
                provider = Provider::xbox;
                break;
            }
        }
    }
    if (provider == Provider::xbox) {
        auto input = std::unique_ptr<ControllerInput>(new ControllerInput(nullptr, nullptr, L"Xbox / XInput"));
        input->slot_ = xbox_slot;
        input->automatic_ = xbox_slot < 0;
        return input;
    }
    if (window == nullptr) {
        *error = L"DirectInput requires the owning HUD window";
        return nullptr;
    }
    IDirectInput8W* direct_input = nullptr;
    HRESULT result = DirectInput8Create(GetModuleHandleW(nullptr), DIRECTINPUT_VERSION, IID_IDirectInput8W,
                                        reinterpret_cast<void**>(&direct_input), nullptr);
    if (FAILED(result)) {
        *error = L"DirectInput8Create failed: " + std::to_wstring(result);
        return nullptr;
    }
    std::vector<DeviceCandidate> candidates;
    result = direct_input->EnumDevices(DI8DEVCLASS_GAMECTRL, CollectController, &candidates, DIEDFL_ATTACHEDONLY);
    if (FAILED(result)) {
        *error = L"DirectInput controller enumeration failed: " + std::to_wstring(result);
        direct_input->Release();
        return nullptr;
    }
    const bool ultimate = provider != Provider::sony;
    std::erase_if(candidates, [ultimate](const auto& item) { return item.ultimate != ultimate; });
    if (candidates.empty() && provider == Provider::automatic) {
        direct_input->Release();
        return Create(window, Provider::xbox, xbox_slot, error);
    }
    if (candidates.empty()) {
        *error = L"Selected DirectInput device not found";
        direct_input->Release();
        return nullptr;
    }
    if (candidates.size() != 1) {
        *error = L"Connect one matching DirectInput device";
        direct_input->Release();
        return nullptr;
    }

    IDirectInputDevice8W* device = nullptr;
    result = direct_input->CreateDevice(candidates[0].instance_guid, &device, nullptr);
    if (FAILED(result)) {
        *error = L"DirectInput failed to open the controller: " + std::to_wstring(result);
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
    result =
        device->SetCooperativeLevel(window, DISCL_BACKGROUND | (exclusive ? DISCL_EXCLUSIVE : DISCL_NONEXCLUSIVE));
    if (FAILED(result)) {
        *error = L"DirectInput failed to configure background access: " + std::to_wstring(result);
        device->Release();
        direct_input->Release();
        return nullptr;
    }
    if (!SetAxisRange(device, DIJOFS_X, error) || !SetAxisRange(device, DIJOFS_Y, error) ||
        !SetAxisRange(device, DIJOFS_Z, error) || !SetAxisRange(device, DIJOFS_RZ, error)) {
        device->Release();
        direct_input->Release();
        return nullptr;
    }
    result = device->Acquire();
    if (FAILED(result)) {
        *error = L"DirectInput failed to acquire the controller: " + std::to_wstring(result);
        device->Release();
        direct_input->Release();
        return nullptr;
    }
    auto input = std::unique_ptr<ControllerInput>(new ControllerInput(
        direct_input, device, ultimate ? L"8BitDo Ultimate 2 / Xbox layout" : candidates[0].product_name));
    input->ultimate_ = ultimate;
    return input;
}

bool ControllerInput::Poll(ControllerState* state, std::wstring* error) {
    if (state == nullptr) {
        *error = L"controller state output is required";
        return false;
    }
    if (!device_) {
        *state = {};
        for (int i = 0; i < XUSER_MAX_COUNT; ++i) {
            if (slot_ >= 0 && slot_ != i)
                continue;
            XINPUT_STATE raw{};
            const DWORD result = XInputGetState(static_cast<DWORD>(i), &raw);
            if (result == ERROR_DEVICE_NOT_CONNECTED)
                continue;
            if (result != ERROR_SUCCESS) {
                *error = L"XInputGetState failed: " + std::to_wstring(result);
                return false;
            }
            slot_ = i;
            product_name_ = L"Xbox / XInput " + std::to_wstring(i + 1);
            const auto& pad = raw.Gamepad;
            *state = DecodeXbox(pad.wButtons, pad.bLeftTrigger, pad.bRightTrigger, pad.sThumbLX, pad.sThumbLY,
                                pad.sThumbRX, pad.sThumbRY);
            return true;
        }
        if (automatic_)
            slot_ = -1;
        return true;
    }
    HRESULT result = device_->Poll();
    if (result == DIERR_INPUTLOST || result == DIERR_NOTACQUIRED ||
        result == static_cast<HRESULT>(DIERR_UNPLUGGED)) {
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
    if (result == DIERR_INPUTLOST || result == DIERR_NOTACQUIRED ||
        result == static_cast<HRESULT>(DIERR_UNPLUGGED)) {
        *state = ControllerState{};
        return true;
    }
    if (FAILED(result)) {
        *error = L"DirectInput controller state read failed: " + std::to_wstring(result);
        return false;
    }
    state->connected = true;
    state->buttons = DecodeButtons(native_state, ultimate_);
    state->right_x = NormalizeAxis(native_state.lZ, 5898);
    state->right_y = NormalizeAxis(native_state.lRz, 5898);
    state->left_x = NormalizeAxis(native_state.lX, 5898);
    state->left_y = NormalizeAxis(native_state.lY, 5898);
    return true;
}

const std::wstring& ControllerInput::ProductName() const {
    return product_name_;
}

} // namespace navshift
