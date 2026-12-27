// Test-only x64 ABI fixture. No bus, installed client, controller or driver access.
#include <windows.h>
#include <xinput.h>

namespace {
constexpr ULONG ok = 0x20000000;
XINPUT_STATE current{};
bool attached = false;
} // namespace

extern "C" {
__declspec(dllexport) void* vigem_alloc() {
    return &current;
}
__declspec(dllexport) void vigem_free(void*) {}
__declspec(dllexport) ULONG vigem_connect(void*) {
    return ok;
}
__declspec(dllexport) void vigem_disconnect(void*) {}
__declspec(dllexport) void* vigem_target_x360_alloc() {
    return &current;
}
__declspec(dllexport) void vigem_target_free(void*) {}
__declspec(dllexport) ULONG vigem_target_add(void*, void*) {
    attached = true;
    return ok;
}
__declspec(dllexport) ULONG vigem_target_remove(void*, void*) {
    attached = false;
    return current.Gamepad.wButtons == 0 ? ok : 0;
}
__declspec(dllexport) ULONG vigem_target_x360_get_user_index(void*, void*, ULONG* slot) {
    *slot = 2;
    return attached ? ok : 0;
}
__declspec(dllexport) ULONG vigem_target_x360_update(void*, void*, XINPUT_GAMEPAD pad) {
    if (!attached || (pad.wButtons & XINPUT_GAMEPAD_START))
        return 0;
    current.Gamepad = pad;
    ++current.dwPacketNumber;
    return ok;
}
__declspec(dllexport) DWORD WINAPI ReadFixture(DWORD slot, XINPUT_STATE* state) {
    if (!attached || slot != 2)
        return ERROR_DEVICE_NOT_CONNECTED;
    *state = current;
    return ERROR_SUCCESS;
}
}
