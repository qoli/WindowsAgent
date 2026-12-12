#pragma once

#include "pad.h"

#include <windows.h>
#include <xinput.h>

#include <algorithm>
#include <string>

namespace navshift {

// Read-only client for WindowsAgent's private gamepad. No system controller
// is registered, so Steam cannot translate the same report a second time.
class PrivateGamepad final {
  public:
    explicit PrivateGamepad(const std::wstring& name = PipeName()) : name_(name) {}
    PrivateGamepad(const PrivateGamepad&) = delete;
    PrivateGamepad& operator=(const PrivateGamepad&) = delete;
    ~PrivateGamepad() { Disconnect(); }

    static std::wstring PipeName() {
        DWORD session = 0;
        if (!ProcessIdToSessionId(GetCurrentProcessId(), &session) || !session)
            return {};
        return LR"(\\.\pipe\WindowsAgent.Gamepad.Private.v1.)" + std::to_wstring(session);
    }

    ControllerState Poll(DWORD owner, std::uint64_t now) {
        if (pipe_ == INVALID_HANDLE_VALUE) {
            if (now < retry_)
                return {};
            retry_ = now + 250;
            pipe_ = CreateFileW(name_.c_str(), GENERIC_READ, 0, nullptr, OPEN_EXISTING,
                                SECURITY_SQOS_PRESENT | SECURITY_IDENTIFICATION, nullptr);
            ULONG server = 0;
            if (pipe_ == INVALID_HANDLE_VALUE || !GetNamedPipeServerProcessId(pipe_, &server) ||
                !owner || owner != server)
                return Disconnect();
            last_ = now;
        }

        // Never apply a backlog after a stall. The only reader takes at most
        // the bytes PeekNamedPipe reported, including across partial frames.
        if (now - last_ >= 150)
            return Disconnect();
        DWORD available = 0;
        if (!PeekNamedPipe(pipe_, nullptr, 0, nullptr, &available, nullptr) || available > 32 * sizeof(report_))
            return Disconnect();
        while (available) {
            DWORD count = 0;
            const DWORD size = std::min<DWORD>(available, sizeof(report_) - offset_);
            auto* bytes = reinterpret_cast<unsigned char*>(&report_);
            if (!ReadFile(pipe_, bytes + offset_, size, &count, nullptr) || !count)
                return Disconnect();
            offset_ += count;
            available -= count;
            if (offset_ == sizeof(report_)) {
                offset_ = 0;
                last_ = now;
                state_ = DecodeXbox(report_.wButtons, report_.bLeftTrigger, report_.bRightTrigger,
                                    report_.sThumbLX, report_.sThumbLY, report_.sThumbRX, report_.sThumbRY);
            }
        }
        return state_;
    }

  private:
    ControllerState Disconnect() {
        if (pipe_ != INVALID_HANDLE_VALUE)
            CloseHandle(pipe_);
        pipe_ = INVALID_HANDLE_VALUE;
        offset_ = 0;
        state_ = {};
        return {};
    }

    static_assert(sizeof(XINPUT_GAMEPAD) == 12);
    std::wstring name_;
    HANDLE pipe_ = INVALID_HANDLE_VALUE;
    XINPUT_GAMEPAD report_{};
    DWORD offset_ = 0;
    std::uint64_t last_ = 0, retry_ = 0;
    ControllerState state_{};
};
} // namespace navshift
