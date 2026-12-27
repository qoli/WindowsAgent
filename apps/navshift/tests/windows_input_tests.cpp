#include "windows_input.h"
#include "private_gamepad.h"
#include <iostream>
#include <sstream>

namespace {
std::vector<INPUT> events;
std::vector<std::size_t> moves;
bool reject_mouse = false;
bool reject_move = true;
int down_key = 0;
UINT batch_limit = 0;
SHORT WINAPI KeyState(int key) {
    return key == down_key ? -32768 : 0;
}
UINT WINAPI RecordBatch(UINT count, LPINPUT input, int size) {
    if (size != sizeof(INPUT))
        return 0;
    const UINT sent = count == 1 || count <= batch_limit ? count : batch_limit;
    events.insert(events.end(), input, input + sent);
    return sent;
}
BOOL WINAPI Move(int, int) {
    if (reject_move) {
        SetLastError(ERROR_ACCESS_DENIED);
        return FALSE;
    }
    moves.push_back(events.size());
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
    {
        const auto pid = GetCurrentProcessId();
        // CI can run in session 0, where the live per-login pipe is unavailable.
        const auto name = LR"(\\.\pipe\Navshift.Test.)" + std::to_wstring(pid);
        auto listen = [&] {
            return CreateNamedPipeW(name.c_str(), PIPE_ACCESS_OUTBOUND | FILE_FLAG_FIRST_PIPE_INSTANCE,
                                    PIPE_TYPE_BYTE | PIPE_REJECT_REMOTE_CLIENTS, 1, 1024, 0, 0, nullptr);
        };
        HANDLE pipe = listen();
        CHECK(pipe != INVALID_HANDLE_VALUE);
        PrivateGamepad pad(name);
        CHECK(!pad.Poll(pid + 1, 0).connected);
        CHECK(CloseHandle(pipe));
        pipe = listen();
        CHECK(pipe != INVALID_HANDLE_VALUE);
        CHECK(!pad.Poll(pid, 300).connected);
        XINPUT_GAMEPAD report{XINPUT_GAMEPAD_DPAD_RIGHT, 0, 200, 0, 32767, -32768, 0};
        auto* bytes = reinterpret_cast<unsigned char*>(&report);
        DWORD written = 0;
        CHECK(WriteFile(pipe, bytes, 5, &written, nullptr));
        CHECK(!pad.Poll(pid, 301).connected);
        CHECK(WriteFile(pipe, bytes + 5, 7, &written, nullptr));
        const auto sample = pad.Poll(pid, 310);
        CHECK(sample.connected && sample.buttons == (controller_dpad_right | rt));
        CHECK(sample.left_y == -1 && sample.right_x == -1);
        CHECK(WriteFile(pipe, bytes, 3, &written, nullptr));
        CHECK(pad.Poll(pid, 459).connected);
        CHECK(!pad.Poll(pid, 460).connected);
        CHECK(CloseHandle(pipe));
        pipe = listen();
        CHECK(pipe != INVALID_HANDLE_VALUE);
        CHECK(!pad.Poll(pid, 650).connected);
        report = {};
        CHECK(WriteFile(pipe, bytes, 12, &written, nullptr));
        const auto reset = pad.Poll(pid, 660);
        CHECK(reset.connected && !reset.buttons && !reset.right_x);
        CloseHandle(pipe);
        CHECK(!pad.Poll(pid, 670).connected);
    }
    // Use the real Windows scan-code translation, but never send to the foreground.
    WindowsInput input(Record, Move);
    std::wstring error;
    {
        WindowsInput keyboard(RecordBatch, Move, KeyState);
        AppShortcuts defaults;
        const std::vector<int> remapped{win_key, control, tab};
        batch_limit = 6;
        CHECK(keyboard.PressShortcut({}, &error) && events.empty());
        for (int key : {VK_CONTROL, VK_MENU, VK_SHIFT, VK_LWIN, VK_RWIN, VK_TAB}) {
            down_key = key;
            CHECK(!keyboard.PressShortcut(remapped, &error) && events.empty());
        }
        down_key = 0;
        CHECK(keyboard.PressShortcut(defaults.task_switcher, &error) && events.size() == 6);
        CHECK(events[0].ki.wScan == 0x1d && events[1].ki.wScan == 0x38 && events[2].ki.wScan == 0x0f);
        events.clear();
        CHECK(keyboard.PressShortcut({alt}, &error) && events.size() == 2);
        CHECK(events[0].ki.wScan == 0x38 && events[1].ki.dwFlags == (KEYEVENTF_SCANCODE | KEYEVENTF_KEYUP));
        for (batch_limit = 0; batch_limit <= 6; ++batch_limit) {
            events.clear();
            CHECK(keyboard.PressShortcut(remapped, &error) == (batch_limit == 6));
            // Even a partial send releases exactly the keys whose down event was accepted.
            const auto pressed = batch_limit < 3 ? batch_limit : 3;
            CHECK(events.size() == 2 * pressed);
            constexpr int scans[]{0x5b, 0x1d, 0x0f};
            for (UINT i = 0; i < pressed; ++i) {
                const auto& down = events[i].ki;
                const auto& up = events[events.size() - i - 1].ki;
                CHECK(down.wScan == scans[i] && up.wScan == down.wScan);
                CHECK(down.dwFlags == (KEYEVENTF_SCANCODE | (i ? 0 : KEYEVENTF_EXTENDEDKEY)));
                CHECK(up.dwFlags == (down.dwFlags | KEYEVENTF_KEYUP));
                CHECK(!down.dwExtraInfo && !up.dwExtraInfo);
            }
            CHECK(keyboard.ReleaseAll() && events.size() == 2 * pressed);
        }
        events.clear();
    }
    {
        using Wake = WindowsInput::WakeResult;
        CURSORINFO info{};
        auto wake = [&](DWORD flags, long x, long y) {
            info.flags = flags;
            info.ptScreenPos = {x, y};
            return input.WakeAppCursor(info, {0, 0, 2560, 1440});
        };
        CHECK(wake(0, 15, 10) == Wake::skipped);
        CHECK(wake(CURSOR_SUPPRESSED, -1, 10) == Wake::skipped);
        CHECK(wake(CURSOR_SUPPRESSED, 2560, 10) == Wake::skipped);
        reject_mouse = true;
        CHECK(wake(CURSOR_SUPPRESSED, 1, 1) == Wake::failed && events.empty());
        reject_mouse = false;
        for (PixelPoint p : {PixelPoint{0, 0}, PixelPoint{1844, 326}, PixelPoint{2559, 1439}}) {
            CHECK(wake(CURSOR_SUPPRESSED, p.x, p.y) == Wake::sent);
            CHECK(wake(CURSOR_SUPPRESSED, p.x, p.y) == Wake::skipped);
            CHECK(wake(CURSOR_SHOWING, p.x, p.y) == Wake::skipped);
            CHECK(events.size() == 1 && events.front().type == INPUT_MOUSE && moves.empty());
            const auto& mouse = events.front().mi;
            CHECK(mouse.dwFlags == (MOUSEEVENTF_MOVE | MOUSEEVENTF_ABSOLUTE));
            CHECK(mouse.dx * 2560 / 65536 == p.x && mouse.dy * 1440 / 65536 == p.y);
            events.clear();
        }
    }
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
    CHECK(!events[0].ki.dwExtraInfo && !events[5].ki.dwExtraInfo);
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
    // Exercise the CoH3 controller path with a recording mouse and real keyboard scan codes.
    Controls c;
    c.SetMode(Mode::game);
    c.game.coh3 = true;
    std::uint64_t now = 0;
    auto tick = [&](std::uint32_t buttons) {
        const auto next = c.Tick({true, buttons}, now += 16, {512, 400}, {0, 0, 2560, 1440});
        return input.Apply(next, &error, next.target);
    };
    events.clear();
    CHECK(tick(0) && tick(controller_x | controller_dpad_right) && input.ReleaseAll());
    CHECK(events.size() == 4 && events[0].ki.wScan == 0x1d && events[3].ki.wScan == 0x1d);
    CHECK((events[0].ki.dwExtraInfo & 1) && events[0].ki.dwExtraInfo == events[3].ki.dwExtraInfo);
    CHECK(events[3].ki.dwFlags == (KEYEVENTF_SCANCODE | KEYEVENTF_KEYUP));
    CHECK(events[1].ki.wScan == 3 && !events[1].ki.dwExtraInfo && !events[2].ki.dwExtraInfo);
    GameShortcutGuard guard;
    for (auto [button, scan] : {std::pair{controller_dpad_right, 3}, {controller_dpad_down, 4}}) {
        events.clear();
        auto step = [&](std::uint32_t buttons, bool win) {
            auto next = c.Tick({true, buttons}, now += 16, {512, 400}, {0, 0, 2560, 1440});
            guard.Filter(next, win);
            return input.Apply(next, &error);
        };
        CHECK(step(0, true) && step(button, true) && step(button, false) && step(0, false));
        CHECK(events.empty());
        CHECK(step(button, false) && step(button, true) && step(button, false) && step(0, false));
        CHECK(events.size() == 2 && events[0].ki.wScan == scan && events[1].ki.wScan == scan);
        CHECK(events[0].ki.dwFlags == KEYEVENTF_SCANCODE &&
              events[1].ki.dwFlags == (KEYEVENTF_SCANCODE | KEYEVENTF_KEYUP));
    }
    events.clear();
    moves.clear();
    CHECK(tick(0) && tick(controller_y) && tick(0) && tick(controller_a) && tick(controller_a));
    CHECK(tick(0) && tick(0));
    CHECK(events.size() == 2 && events[0].mi.dwFlags == MOUSEEVENTF_LEFTDOWN &&
          events[1].mi.dwFlags == MOUSEEVENTF_LEFTUP);
    CHECK(moves == (std::vector<std::size_t>{0, 2}));
    for (auto [button, scan] : {std::pair{controller_dpad_up, 0x33}, {controller_dpad_down, 0x34},
                                {controller_dpad_right, 0x32}}) {
        events.clear();
        CHECK(tick(view | button) && tick(button) && tick(0));
        CHECK(events.size() == 2 && events[0].ki.wScan == scan && events[1].ki.wScan == scan);
        CHECK(events[0].ki.dwFlags == KEYEVENTF_SCANCODE &&
              events[1].ki.dwFlags == (KEYEVENTF_SCANCODE | KEYEVENTF_KEYUP));
    }
    {
        GameProfile config;
        CHECK(CheckProfileFile(L"default.ini", &config, &error) && !config.mapping);
        CHECK(CheckProfileFile(L"macros.example.ini", &config, &error) && config.mapping && !config.UsesPad());
        CHECK(CheckProfileFile(L"xbox.example.ini", &config, &error) && config.UsesPad());
        CHECK(!CheckProfileFile(L"../macros.example.ini", &config, &error));
        CHECK(!CheckProfileFile(L"missing.exe.ini", &config, &error));
        CHECK(!CheckProfileFile(L"app.ini", &config, &error));
        CHECK(config.UsesPad());
        WindowsInput guarded(Record, Move, KeyState);
        events.clear();
        down_key = VK_SHIFT;
        Actions hold;
        hold.held = {shift, 'Q'};
        CHECK(!guarded.Apply(hold, &error, std::nullopt, true) && events.empty());
        down_key = 0;
        CHECK(guarded.Apply(hold, &error, std::nullopt, true) && events.size() == 2);
        down_key = VK_SHIFT;
        CHECK(guarded.Apply(hold, &error, std::nullopt, true) && events.size() == 2);
        CHECK(guarded.ReleaseAll() && events.size() == 4);
        down_key = 0;
    }
    // Full macro path, with the real Windows key translation and recording senders.
    c.SetMode(Mode::game);
    std::istringstream macro("Adapter=None\nY=Macro.Play\n[Macro.Play]\n"
                             "Steps=Down(Shift),Click(X1,32),Click(X2,32),Click(Middle,16),Up(Shift),Wheel(2)");
    CHECK(ReadProfile(macro, &c.game, &error));
    events.clear();
    CHECK(tick(0) && tick(controller_y));
    for (int step = 0; step < 14; ++step)
        CHECK(tick(0));
    CHECK(events.size() == 9);
    CHECK(events[0].ki.wScan == 0x2a && events[7].ki.wScan == 0x2a && (events[7].ki.dwFlags & KEYEVENTF_KEYUP));
    CHECK(events[1].mi.dwFlags == MOUSEEVENTF_XDOWN && events[1].mi.mouseData == XBUTTON1);
    CHECK(events[2].mi.dwFlags == MOUSEEVENTF_XUP && events[2].mi.mouseData == XBUTTON1);
    CHECK(events[3].mi.dwFlags == MOUSEEVENTF_XDOWN && events[3].mi.mouseData == XBUTTON2);
    CHECK(events[4].mi.dwFlags == MOUSEEVENTF_XUP && events[4].mi.mouseData == XBUTTON2);
    CHECK(events[5].mi.dwFlags == MOUSEEVENTF_MIDDLEDOWN && events[6].mi.dwFlags == MOUSEEVENTF_MIDDLEUP);
    CHECK(events[8].mi.dwFlags == MOUSEEVENTF_WHEEL && events[8].mi.mouseData == 240);
    events.clear();
    CHECK(tick(controller_y));
    reject_mouse = true;
    CHECK(!tick(0));
    CHECK(events.size() == 2 && (events[1].ki.dwFlags & KEYEVENTF_KEYUP));
    reject_mouse = false;
    c.Reset();
    CHECK(tick(0) && tick(0) && events.size() == 2);
    events.clear();
    action = {};
    action.held = {shift};
    action.tap = shift;
    CHECK(input.Apply(action, &error) && events.size() == 1);
    CHECK(input.ReleaseAll() && events.size() == 2 && (events[1].ki.dwFlags & KEYEVENTF_KEYUP));
    std::cout << "windows_input_tests passed\n";
}
