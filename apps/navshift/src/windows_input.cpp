#include "windows_input.h"
#include "parser_client.h"

#include <algorithm>
#include <fstream>

namespace navshift {
bool WindowsInput::Send(INPUT event) {
    SetLastError(ERROR_SUCCESS);
    return sender_(1, &event, sizeof(INPUT)) == 1;
}

WindowsInput::WakeResult WindowsInput::WakeAppCursor(const CURSORINFO& cursor, PixelRect primary) {
    // SetCursorPos doesn't clear shell suppression. Never override a deliberately
    // hidden cursor or keep generating input if Windows leaves it suppressed.
    if (!(cursor.flags & CURSOR_SUPPRESSED)) {
        wake_sent_ = false;
        return WakeResult::skipped;
    }
    const auto [x, y] = cursor.ptScreenPos;
    if (wake_sent_ || x < primary.left || x >= primary.right || y < primary.top || y >= primary.bottom)
        return WakeResult::skipped;

    // Aim at the center of the same pixel in SendInput's 16-bit coordinate space.
    auto absolute = [](long pixel, long extent) {
        return static_cast<LONG>((pixel * 65536LL + 32768) / extent);
    };
    INPUT event{};
    event.type = INPUT_MOUSE;
    event.mi.dwFlags = MOUSEEVENTF_MOVE | MOUSEEVENTF_ABSOLUTE;
    event.mi.dx = absolute(x - primary.left, primary.right - primary.left);
    event.mi.dy = absolute(y - primary.top, primary.bottom - primary.top);
    wake_sent_ = Send(event);
    return wake_sent_ ? WakeResult::sent : WakeResult::failed;
}

bool WindowsInput::SendText(wchar_t text) {
    INPUT event{};
    event.type = INPUT_KEYBOARD;
    event.ki.wScan = text;
    event.ki.dwFlags = KEYEVENTF_UNICODE;
    if (!Send(event))
        return false;
    event.ki.dwFlags |= KEYEVENTF_KEYUP;
    return Send(event);
}

static bool MakeKeyInput(int key, bool down, INPUT& event) {
    event = {};
    if (key == mouse_left || key == mouse_right) {
        event.type = INPUT_MOUSE;
        event.mi.dwFlags = key == mouse_left ? (down ? MOUSEEVENTF_LEFTDOWN : MOUSEEVENTF_LEFTUP)
                                             : (down ? MOUSEEVENTF_RIGHTDOWN : MOUSEEVENTF_RIGHTUP);
    } else {
        event.type = INPUT_KEYBOARD;
        event.ki.dwFlags = down ? 0 : KEYEVENTF_KEYUP;
        if (key == game_control) {
            // Tag both edges of the adapter's logical Ctrl. PowerToys Keyboard Manager
            // treats bit 0 (KEYBOARDMANAGER_INJECTED_FLAG) as already translated.
            event.ki.dwExtraInfo = 0x4e530001;
            key = control;
        }
        if (key == browser_back || key == browser_forward) {
            event.ki.wVk = static_cast<WORD>(key);
            event.ki.dwFlags |= KEYEVENTF_EXTENDEDKEY;
        } else {
            const auto scan = MapVirtualKeyW(static_cast<UINT>(key), MAPVK_VK_TO_VSC_EX);
            if (!scan)
                return false;
            event.ki.wScan = static_cast<WORD>(scan & 255U);
            event.ki.dwFlags |= KEYEVENTF_SCANCODE;
            // Some layouts return the keypad scan without the E0 prefix for VK_UP etc.
            if ((scan & 0xff00U) || (key >= VK_PRIOR && key <= VK_DOWN) || key == VK_INSERT || key == VK_DELETE)
                event.ki.dwFlags |= KEYEVENTF_EXTENDEDKEY;
        }
    }
    return true;
}

WindowsInput::~WindowsInput() {
    ReleaseAll();
}

bool WindowsInput::Change(int key, bool down) {
    INPUT event;
    if (!MakeKeyInput(key, down, event) || !Send(event))
        return false;
    if (down)
        held_.push_back(key);
    else
        std::erase(held_, key);
    return true;
}

bool WindowsInput::ReleaseAll() {
    const auto keys = held_;
    for (auto i = keys.rbegin(); i != keys.rend(); ++i)
        Change(*i, false);
    return held_.empty();
}

bool WindowsInput::PressShortcut(const std::vector<int>& keys, std::wstring* error) {
    if (keys.empty())
        return true;
    // Don't combine with or release keys held by another input source.
    for (int key : {VK_CONTROL, VK_MENU, VK_SHIFT, VK_LWIN, VK_RWIN, keys.back()}) {
        if (state_(key) & 0x8000) {
            *error = L"Release keyboard keys and retry";
            return false;
        }
    }
    // Keep all downs and their reverse-order ups together, even when the shell takes focus.
    std::vector<INPUT> events(keys.size() * 2);
    for (std::size_t i = 0; i < keys.size(); ++i) {
        if (!MakeKeyInput(keys[i], true, events[i])) {
            *error = L"Cannot map shortcut key";
            return false;
        }
        auto& up = events[events.size() - 1 - i];
        up = events[i];
        up.ki.dwFlags |= KEYEVENTF_KEYUP;
    }
    SetLastError(ERROR_SUCCESS);
    const auto sent = sender_(static_cast<UINT>(events.size()), events.data(), sizeof(INPUT));
    if (sent == events.size())
        return true;
    *error = L"Shortcut failed / " + std::to_wstring(GetLastError());
    const auto remaining = std::min<std::size_t>(sent, events.size() - sent);
    held_.insert(held_.end(), keys.begin(), keys.begin() + remaining);
    ReleaseAll();
    return false;
}

bool WindowsInput::Apply(const Actions& actions, std::wstring* error, std::optional<PixelPoint> cursor) {
    auto fail = [&](const wchar_t* operation = L"SendInput") {
        const auto code = GetLastError();
        *error = std::wstring(operation) + L" failed / " + std::to_wstring(code);
        ReleaseAll();
        return false;
    };
    if (cursor) {
        SetLastError(ERROR_SUCCESS);
        if (!move_(cursor->x, cursor->y))
            return fail(L"SetCursorPos");
    }
    const auto keys = held_;
    const auto& next = actions.held;
    for (auto i = keys.rbegin(); i != keys.rend(); ++i) {
        if (std::find(next.begin(), next.end(), *i) == next.end() && !Change(*i, false))
            return fail();
    }
    for (int key : next) {
        if (std::find(held_.begin(), held_.end(), key) == held_.end() && !Change(key, true))
            return fail();
    }
    if (actions.tap && (!Change(actions.tap, true) || !Change(actions.tap, false)))
        return fail();
    if (actions.text && !SendText(actions.text))
        return fail();
    if (actions.wheel) {
        INPUT event{};
        event.type = INPUT_MOUSE;
        event.mi.dwFlags = MOUSEEVENTF_WHEEL;
        event.mi.mouseData = static_cast<DWORD>(actions.wheel * WHEEL_DELTA);
        if (!Send(event))
            return fail();
    }
    return true;
}

bool LoadAppShortcuts(AppShortcuts* shortcuts, std::wstring* error) {
    const auto path = AppDirectory() / L"profiles" / L"app.ini";
    std::error_code ec;
    if (!std::filesystem::exists(path, ec) && !ec) {
        *shortcuts = {};
        return true;
    }
    std::ifstream input(path);
    if (!input) {
        *error = L"Cannot open profiles/app.ini";
        return false;
    }
    return ReadAppShortcuts(input, shortcuts, error);
}

bool LoadGameProfile(HWND foreground, GameProfile* profile, std::wstring* name, std::wstring* error) {
    DWORD pid = 0;
    GetWindowThreadProcessId(foreground, &pid);
    HANDLE process = OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION, FALSE, pid);
    wchar_t path[32768]{};
    DWORD length = static_cast<DWORD>(std::size(path));
    const bool ok = process && QueryFullProcessImageNameW(process, 0, path, &length);
    if (process)
        CloseHandle(process);
    if (!ok) {
        *error = L"Cannot identify foreground game";
        return false;
    }
    const std::wstring exe = std::filesystem::path(path).filename().wstring();
    const auto root = AppDirectory() / L"profiles";
    GameProfile next;
    *name = L"Default";
    for (const std::wstring& file : {std::wstring(L"default.ini"), exe + L".ini"}) {
        std::error_code ec;
        if (!std::filesystem::exists(root / file, ec) && !ec)
            continue;
        std::ifstream input(root / file);
        if (!input) {
            *error = L"Cannot open " + file;
            return false;
        }
        if (!ReadProfile(input, &next, error)) {
            *error = file + L" / " + *error;
            return false;
        }
        if (file != L"default.ini")
            *name = exe;
    }
    *profile = next;
    return true;
}
} // namespace navshift
