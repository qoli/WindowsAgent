#include "virtual_pad.h"

#include <bit>
#include <iostream>

#define CHECK(expr)                                                                                          \
    do {                                                                                                     \
        if (!(expr)) {                                                                                       \
            std::cerr << __LINE__ << " failed: " #expr "\n";                                                 \
            return 1;                                                                                        \
        }                                                                                                    \
    } while (false)

namespace {
bool pending = false, wrong = false;
DWORD WINAPI Read(DWORD slot, XINPUT_STATE* state) {
    if (pending)
        return ERROR_DEVICE_NOT_CONNECTED;
    auto module = GetModuleHandleW(L"pad_fixture.dll");
    if (!module)
        return ERROR_MOD_NOT_FOUND;
    auto fn = std::bit_cast<navshift::VirtualPad::Reader>(GetProcAddress(module, "ReadFixture"));
    if (!fn)
        return ERROR_PROC_NOT_FOUND;
    auto result = fn(slot, state);
    if (wrong)
        state->Gamepad.wButtons = XINPUT_GAMEPAD_A;
    return result;
}
} // namespace

int main(int argc, char** argv) {
    using namespace navshift;
    CHECK(argc == 2);
    std::wstring error;
    std::string arg(argv[1]);
    std::wstring digest(arg.begin(), arg.end());
    const auto dll = std::filesystem::absolute("pad_fixture.dll");
    VirtualPad pad(Read);
    CHECK(!pad.Open(dll, {}, 0, &error));
    CHECK(!pad.Open(dll, std::wstring(64, L'f'), 0, &error));
    CHECK(!GetModuleHandleW(L"pad_fixture.dll"));
    CHECK(pad.Open(dll, digest, 2, &error));
    CHECK(!pad.Poll(&error) && pad.Slot() == -1);
    CHECK(!GetModuleHandleW(L"pad_fixture.dll"));
    CHECK(pad.Open(dll, digest, -1, &error));
    wrong = true;
    CHECK(!pad.Poll(&error));
    wrong = false;
    CHECK(pad.Open(dll, digest, 0, &error));
    pending = true;
    CHECK(pad.Poll(&error) && pad.Slot() == -1);
    pending = false;
    CHECK(pad.Poll(&error) && pad.Slot() == 2);
    XINPUT_STATE state{};
    CHECK(Read(2, &state) == ERROR_SUCCESS && !state.Gamepad.wButtons);
    CHECK(pad.Apply({0, 0, 0, 0, 0, 100, 203}, &error));
    CHECK(Read(2, &state) == ERROR_SUCCESS && state.Gamepad.bLeftTrigger == 100 &&
          state.Gamepad.bRightTrigger == 203);
    const PadOutput pressed{controller_y | lb | lt | rt, -32768, 32767, 1000, -1};
    CHECK(pad.Apply(pressed, &error));
    CHECK(Read(2, &state) == ERROR_SUCCESS);
    CHECK(state.Gamepad.wButtons == (XINPUT_GAMEPAD_Y | XINPUT_GAMEPAD_LEFT_SHOULDER));
    CHECK(state.Gamepad.bLeftTrigger == 255 && state.Gamepad.bRightTrigger == 255);
    CHECK(state.Gamepad.sThumbLX == -32768 && state.Gamepad.sThumbLY == 32767);
    CHECK(state.Gamepad.sThumbRX == 1000 && state.Gamepad.sThumbRY == -1);
    const DWORD packet = state.dwPacketNumber;
    CHECK(pad.Apply(pressed, &error) && Read(2, &state) == ERROR_SUCCESS && state.dwPacketNumber == packet);
    CHECK(!pad.Apply({menu}, &error));
    CHECK(pad.Apply({}, &error));
    CHECK(Read(2, &state) == ERROR_SUCCESS && !state.Gamepad.wButtons && !state.Gamepad.bLeftTrigger &&
          !state.Gamepad.bRightTrigger && !state.Gamepad.sThumbRX && !state.Gamepad.sThumbLX);
    CHECK(pad.Apply(pressed, &error) && pad.Close());
    CHECK(!GetModuleHandleW(L"pad_fixture.dll"));
    CHECK(pad.Close());
    std::cout << "virtual_pad_tests passed\n";
}
