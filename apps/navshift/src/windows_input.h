#pragma once

#include "controls.h"
#include <windows.h>

namespace navshift {

class WindowsInput {
  public:
    using Sender = decltype(&SendInput);
    explicit WindowsInput(Sender sender = &SendInput) : sender_(sender) {}
    WindowsInput(const WindowsInput&) = delete;
    WindowsInput& operator=(const WindowsInput&) = delete;
    ~WindowsInput();
    bool Apply(const Actions& actions, std::wstring* error);
    bool ReleaseAll();

  private:
    Sender sender_;
    bool Send(INPUT event);
    bool SendText(wchar_t text);
    bool SendKey(int key, bool down);
    bool Change(int key, bool down);
    std::vector<int> held_;
};

bool LoadGameProfile(HWND foreground, GameProfile* profile, std::wstring* name, std::wstring* error);

} // namespace navshift
