#pragma once

#include <windows.h>

namespace navshift {

// The owner process alone changes HidHide. Never terminate it on an ordinary HUD exit.
class GamepadRoute {
  public:
    enum class State { shared, acquiring, owned, releasing, failed };
    GamepadRoute() = default;
    ~GamepadRoute();
    GamepadRoute(const GamepadRoute&) = delete;
    GamepadRoute& operator=(const GamepadRoute&) = delete;
    State Update(bool request);
    State Current() const { return state_; }
    DWORD Error() const { return error_; }
    void Shutdown();

  private:
    bool Launch();
    void CloseHandles();
    HANDLE process_ = nullptr, ready_ = nullptr, release_ = nullptr;
    State state_ = State::shared;
    ULONGLONG started_ = 0;
    DWORD error_ = 0;
};

} // namespace navshift
