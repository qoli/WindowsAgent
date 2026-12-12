#include "windows_input.h"
#include <iostream>

namespace {
std::vector<INPUT> events;
bool reject_mouse = false;
bool reject_move = true;
BOOL WINAPI Move(int, int) {
    if (reject_move) {
        SetLastError(ERROR_ACCESS_DENIED);
        return FALSE;
    }
    return TRUE;
}
UINT WINAPI Record(UINT count, LPINPUT event, int size) {
    if (count != 1 || size != sizeof(INPUT) || (reject_mouse && event->type == INPUT_MOUSE))
        return 0;
    events.push_back(*event);
    return 1;
}
} // namespace

#define CHECK(expr)                                                                                               \
    do {                                                                                                          \
        if (!(expr)) {                                                                                            \
            std::cerr << __LINE__ << " failed: " #expr "\n";                                                      \
            return 1;                                                                                             \
        }                                                                                                         \
    } while (false)

int main() {
    using namespace navshift;
    // Use the real Windows scan-code translation, but never send to the foreground.
    WindowsInput input(Record, Move);
    std::wstring error;
    Actions action;
    action.held = {control, '1', mouse_left};
    CHECK(input.Apply(action, &error));
    CHECK(input.Apply(action, &error) && events.size() == 3);
    CHECK(events[0].ki.wScan == 0x1d && events[1].ki.wScan == 2);
    CHECK(events[2].mi.dwFlags == MOUSEEVENTF_LEFTDOWN);
    CHECK(input.ReleaseAll() && events.size() == 6);
    CHECK(events[3].mi.dwFlags == MOUSEEVENTF_LEFTUP);
    CHECK(events[4].ki.wScan == 2 && (events[4].ki.dwFlags & KEYEVENTF_KEYUP));
    CHECK(events[5].ki.wScan == 0x1d && (events[5].ki.dwFlags & KEYEVENTF_KEYUP));
    events.clear();
    action.held = {arrow_up, mouse_right};
    CHECK(input.Apply(action, &error));
    std::cout << "Up scan=" << events[0].ki.wScan << " flags=" << events[0].ki.dwFlags
              << " map=" << MapVirtualKeyW(VK_UP, MAPVK_VK_TO_VSC_EX) << "\n";
    CHECK(events[0].ki.dwFlags == (KEYEVENTF_EXTENDEDKEY | KEYEVENTF_SCANCODE));
    CHECK(events[0].ki.wScan == 0x48);
    CHECK(events[1].mi.dwFlags == MOUSEEVENTF_RIGHTDOWN);
    CHECK(input.Apply({}, &error) && events[2].mi.dwFlags == MOUSEEVENTF_RIGHTUP);
    events.clear();
    reject_mouse = true;
    CHECK(!input.Apply(action, &error));
    CHECK(events.size() == 2 && (events.back().ki.dwFlags & KEYEVENTF_KEYUP));
    reject_mouse = false;
    events.clear();
    action = {};
    action.wheel = -1;
    action.text = L'@';
    CHECK(input.Apply(action, &error));
    CHECK(events.size() == 3 && events[0].ki.wScan == '@' && events[0].ki.dwFlags == KEYEVENTF_UNICODE);
    CHECK(events[1].ki.dwFlags == (KEYEVENTF_UNICODE | KEYEVENTF_KEYUP));
    CHECK(events[2].mi.dwFlags == MOUSEEVENTF_WHEEL && static_cast<LONG>(events[2].mi.mouseData) == -120);
    events.clear();
    action = {};
    action.held = {mouse_left};
    CHECK(input.Apply(action, &error));
    action.tap = enter;
    CHECK(!input.Apply(action, &error, PixelPoint{20, 30}));
    CHECK(error == L"SetCursorPos failed / 5");
    CHECK(events.size() == 2 && events.back().mi.dwFlags == MOUSEEVENTF_LEFTUP);
    reject_move = false;
    CHECK(input.Apply({}, &error, PixelPoint{10, 20}) && events.size() == 2);
    CHECK(input.Apply(action, &error, PixelPoint{20, 30}) && events.size() == 5);
    reject_mouse = true;
    CHECK(!input.ReleaseAll());
    reject_mouse = false;
    CHECK(input.ReleaseAll() && events.size() == 6 && events.back().mi.dwFlags == MOUSEEVENTF_LEFTUP);
    for (auto [key, scan] : {std::pair{escape, 1}, {enter, 28}, {space, 57}, {delete_key, 83}}) {
        events.clear();
        action = {};
        action.held = {key};
        CHECK(input.Apply(action, &error) && input.Apply(action, &error));
        CHECK(events.size() == 1 && events.front().ki.wScan == scan);
        const DWORD flags = KEYEVENTF_SCANCODE | (key == delete_key ? KEYEVENTF_EXTENDEDKEY : 0);
        CHECK(events.front().ki.dwFlags == flags);
        CHECK(input.Apply({}, &error) && events.size() == 2);
        CHECK(events.back().ki.dwFlags == (flags | KEYEVENTF_KEYUP));
    }
    std::cout << "windows_input_tests passed\n";
}
