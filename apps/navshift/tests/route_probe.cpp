// Run as an ordinary second application, outside the HidHide allowlist.
// Subscribe to game controllers only. Never record the contents of reports.
#include "controller_input.h"
#include <xinput.h>
#include <cstdio>
#include <string_view>
#include <vector>

namespace {
int reports = 0, all_reports = 0;
bool IsTarget(HANDLE handle) {
    RID_DEVICE_INFO info{};
    UINT size = info.cbSize = sizeof(info);
    return GetRawInputDeviceInfoW(handle, RIDI_DEVICEINFO, &info, &size) != UINT(-1) &&
           info.dwType == RIM_TYPEHID && info.hid.dwVendorId == 0x2dc8 && info.hid.dwProductId == 0x6012;
}
LRESULT CALLBACK Receive(HWND hwnd, UINT msg, WPARAM wp, LPARAM lp) {
    if (msg == WM_INPUT) {
        ++all_reports;
        RAWINPUTHEADER header{};
        UINT size = sizeof(header);
        if (GetRawInputData(reinterpret_cast<HRAWINPUT>(lp), RID_HEADER, &header, &size, sizeof(header)) ==
                sizeof(header) &&
            IsTarget(header.hDevice))
            ++reports;
    }
    return DefWindowProcW(hwnd, msg, wp, lp);
}
} // namespace

int main(int argc, char** argv) {
    const std::string_view expected = argc == 2 ? argv[1] : "";
    if (expected != "hidden" && expected != "visible") {
        std::fprintf(stderr, "Usage: route_probe.exe hidden|visible (only the Ultimate 2 connected)\n");
        return 6;
    }
    WNDCLASSW wc{};
    wc.hInstance = GetModuleHandleW(nullptr);
    wc.lpszClassName = L"NavshiftRouteProbe";
    wc.lpfnWndProc = Receive;
    if (!RegisterClassW(&wc))
        return 1;
    HWND window = CreateWindowExW(WS_EX_NOACTIVATE, wc.lpszClassName, L"", WS_POPUP, 0, 0, 1, 1, nullptr, nullptr,
                                  wc.hInstance, nullptr);
    RAWINPUTDEVICE pads[] = {{1, 4, RIDEV_INPUTSINK, window}, {1, 5, RIDEV_INPUTSINK, window}};
    if (!window || !RegisterRawInputDevices(pads, 2, sizeof(RAWINPUTDEVICE)))
        return 2;
    UINT count = 0;
    if (GetRawInputDeviceList(nullptr, &count, sizeof(RAWINPUTDEVICELIST)) != 0)
        return 3;
    std::vector<RAWINPUTDEVICELIST> devices(count);
    if (GetRawInputDeviceList(devices.data(), &count, sizeof(RAWINPUTDEVICELIST)) == UINT(-1))
        return 4;
    int targets = 0, opened = 0, last_error = 0;
    for (auto device : devices) {
        if (device.dwType != RIM_TYPEHID || !IsTarget(device.hDevice))
            continue;
        ++targets;
        wchar_t path[1024]{};
        UINT size = 1024;
        if (GetRawInputDeviceInfoW(device.hDevice, RIDI_DEVICENAME, path, &size) == UINT(-1))
            return 5;
        HANDLE file = CreateFileW(path, GENERIC_READ, FILE_SHARE_READ | FILE_SHARE_WRITE, nullptr, OPEN_EXISTING,
                                  0, nullptr);
        if (file != INVALID_HANDLE_VALUE) {
            ++opened;
            CloseHandle(file);
        } else
            last_error = GetLastError();
    }
    int slots = 0;
    XINPUT_STATE sample{};
    for (DWORD i = 0; i < XUSER_MAX_COUNT; ++i)
        slots += XInputGetState(i, &sample) == ERROR_SUCCESS;
    const auto end = GetTickCount64() + 1600;
    while (GetTickCount64() < end) {
        MSG message{};
        while (PeekMessageW(&message, nullptr, 0, 0, PM_REMOVE))
            DispatchMessageW(&message);
        Sleep(5);
    }
    std::wstring error;
    auto input = navshift::ControllerInput::Create(window, navshift::Provider::ultimate, -1, &error);
    navshift::ControllerState state{};
    const bool direct = input && input->Poll(&state, &error) && state.connected;
    std::printf("AnyPadReports=%d RawDevices=%d RawReports=%d HIDReadHandles=%d OpenError=%d DirectInput=%d "
                "XInputSlots=%d\n",
                all_reports, targets, reports, opened, last_error, direct, slots);
    input.reset();
    DestroyWindow(window);
    const bool hidden = !all_reports && !targets && !opened && !direct && !slots;
    const bool visible = targets == 1 && reports && opened == 1 && direct && !slots;
    return (expected == "hidden" ? hidden : visible) ? 0 : 7;
}
