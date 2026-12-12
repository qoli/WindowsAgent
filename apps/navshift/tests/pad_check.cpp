// A passive check for a PC in use. No window activation, desktop capture or input injection.
#include "controller_input.h"
#include <cstdio>
#include <cmath>

int main() {
    using namespace navshift;
    std::wstring error;
    HWND window = CreateWindowExW(WS_EX_NOACTIVATE, L"STATIC", L"Navshift input check", WS_POPUP, 0, 0, 1, 1,
                                  nullptr, nullptr, GetModuleHandleW(nullptr), nullptr);
    auto input = ControllerInput::Create(window, Provider::automatic, -1, &error);
    if (!input) {
        std::fwprintf(stderr, L"%ls\n", error.c_str());
        return 1;
    }
    ControllerState state;
    bool left = false, right = false, dpad = false, face = false, shoulder = false;
    const auto end = GetTickCount64() + 120000;
    while (GetTickCount64() < end) {
        if (!input->Poll(&state, &error) || !state.connected) {
            std::fwprintf(stderr, L"Disconnected. %ls\n", error.c_str());
            return 2;
        }
        left |= std::abs(state.left_x) + std::abs(state.left_y) > .25F;
        right |= std::abs(state.right_x) + std::abs(state.right_y) > .25F;
        dpad |= (state.buttons & 15) != 0;
        face |= (state.buttons & (controller_a | controller_b | controller_x | controller_y)) != 0;
        shoulder |= (state.buttons & (lb | rb | lt | rt)) != 0;
        if (left && right && face && dpad && shoulder)
            break;
        Sleep(12);
    }
    std::wprintf(L"%ls connected. Left=%d Right=%d DPad=%d Face=%d ShoulderOrTrigger=%d\n",
                 input->ProductName().c_str(), left, right, dpad, face, shoulder);
    input.reset();
    DestroyWindow(window);
    return (left && right && face && dpad && shoulder) ? 0 : 3;
}
