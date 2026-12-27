#pragma once

#include "controls.h"
#include "virtual_pad.h"
#include <windows.h>

namespace navshift {

class WindowsInput {
  public:
    using Sender = decltype(&SendInput);
    using CursorMover = decltype(&SetCursorPos);
    using KeyState = decltype(&GetAsyncKeyState);
    explicit WindowsInput(Sender sender = &SendInput, CursorMover move = &SetCursorPos,
                          KeyState state = &GetAsyncKeyState)
        : sender_(sender), move_(move), state_(state) {}
    WindowsInput(const WindowsInput&) = delete;
    WindowsInput& operator=(const WindowsInput&) = delete;
    ~WindowsInput();
    bool Apply(const Actions& actions, std::wstring* error, std::optional<PixelPoint> cursor = std::nullopt,
               bool protect_held = false);
    enum class WakeResult { skipped, sent, failed };
    WakeResult WakeAppCursor(const CURSORINFO& cursor, PixelRect primary);
    bool PressShortcut(const std::vector<int>& keys, std::wstring* error);
    bool ReleaseAll();
    VirtualPad& Pad() { return pad_; }

  private:
    VirtualPad pad_;
    bool wake_sent_ = false;
    Sender sender_;
    CursorMover move_;
    KeyState state_;
    bool Send(INPUT event);
    bool SendText(wchar_t text);
    bool Change(int key, bool down);
    std::vector<int> held_;
};

bool LoadAppShortcuts(AppShortcuts* shortcuts, std::wstring* error);
bool CheckProfileFile(const std::wstring& filename, GameProfile* profile, std::wstring* error);
bool LoadGameProfile(HWND foreground, GameProfile* profile, std::wstring* name, std::wstring* error);

} // namespace navshift
