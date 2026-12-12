#include "gamepad_route.h"
#include "parser_client.h"

#include <utility>

namespace navshift {

GamepadRoute::~GamepadRoute() {
    Shutdown();
}

void GamepadRoute::CloseHandles() {
    for (auto handle : {&ready_, &release_, &process_})
        if (*handle)
            CloseHandle(std::exchange(*handle, nullptr));
}

void GamepadRoute::Shutdown() {
    if (process_) {
        SetEvent(release_);
        WaitForSingleObject(process_, 6000);
    }
    CloseHandles();
}

bool GamepadRoute::Launch() {
    const std::wstring id = std::to_wstring(GetCurrentProcessId());
    ready_ = CreateEventW(nullptr, TRUE, FALSE, (L"Local\\Navshift.Ready." + id).c_str());
    if (!ready_ || GetLastError() == ERROR_ALREADY_EXISTS)
        return false;
    release_ = CreateEventW(nullptr, TRUE, FALSE, (L"Local\\Navshift.Release." + id).c_str());
    if (!release_ || GetLastError() == ERROR_ALREADY_EXISTS)
        return false;
    const auto path = AppDirectory() / L"parser" / L"Navshift.Parser.exe";
    std::wstring args = L"\"" + path.wstring() + L"\" --gamepad-owner " + id;
    STARTUPINFOW si{};
    si.cb = sizeof(si);
    PROCESS_INFORMATION pi{};
    if (!CreateProcessW(path.c_str(), args.data(), nullptr, nullptr, FALSE, CREATE_NO_WINDOW, nullptr,
                        path.parent_path().c_str(), &si, &pi))
        return false;
    CloseHandle(pi.hThread);
    process_ = pi.hProcess;
    started_ = GetTickCount64();
    return true;
}

GamepadRoute::State GamepadRoute::Update(bool request) {
    if (process_ && WaitForSingleObject(process_, 0) == WAIT_OBJECT_0) {
        DWORD code = 0;
        GetExitCodeProcess(process_, &code);
        const bool expected = state_ == State::releasing && !code && !error_;
        CloseHandles();
        if (!expected) {
            if (!error_)
                error_ = code ? code : 17;
            return state_ = State::failed;
        }
        state_ = State::shared;
    }
    if (state_ == State::failed && !request)
        state_ = State::shared;
    if (state_ == State::shared && request) {
        error_ = 0;
        if (!Launch()) {
            error_ = GetLastError();
            CloseHandles();
            return state_ = State::failed;
        }
        state_ = State::acquiring;
    }
    if (state_ == State::acquiring) {
        if (WaitForSingleObject(ready_, 0) == WAIT_OBJECT_0)
            state_ = State::owned;
        else if (GetTickCount64() - started_ > 15000) {
            error_ = ERROR_TIMEOUT;
            request = false;
        }
    }
    if (!request && (state_ == State::acquiring || state_ == State::owned)) {
        SetEvent(release_);
        state_ = State::releasing;
    }
    return state_;
}

} // namespace navshift
