#include "parser_client.h"

#include <array>
#include <utility>

namespace navshift {

std::filesystem::path AppDirectory() {
    std::array<wchar_t, 32768> path{};
    GetModuleFileNameW(nullptr, path.data(), static_cast<DWORD>(path.size()));
    return std::filesystem::path(path.data()).parent_path();
}

namespace {
void Close(HANDLE& handle) {
    if (handle)
        CloseHandle(std::exchange(handle, nullptr));
}
} // namespace

ParserClient::~ParserClient() {
    Stop();
}

void ParserClient::Stop() {
    pending_ = false;
    buffer_.clear();
    Close(input_);
    Close(output_);
    if (process_ && WaitForSingleObject(process_, 100) == WAIT_TIMEOUT)
        TerminateProcess(process_, 1);
    Close(process_);
}

bool ParserClient::Launch() {
    SECURITY_ATTRIBUTES security{sizeof(SECURITY_ATTRIBUTES), nullptr, TRUE};
    HANDLE reader = nullptr, writer = nullptr;
    PROCESS_INFORMATION info{};
    STARTUPINFOW startup{};
    startup.cb = sizeof(startup);
    startup.dwFlags = STARTF_USESTDHANDLES;
    const auto path = AppDirectory() / L"parser" / L"Navshift.Parser.exe";
    std::wstring command = L"\"" + path.wstring() + L"\"";
    bool ok = false;
    if (CreatePipe(&reader, &input_, &security, 0) && CreatePipe(&output_, &writer, &security, 0) &&
        SetHandleInformation(input_, HANDLE_FLAG_INHERIT, 0) &&
        SetHandleInformation(output_, HANDLE_FLAG_INHERIT, 0)) {
        startup.hStdInput = reader;
        startup.hStdOutput = writer;
        startup.hStdError = writer;
        ok = CreateProcessW(path.c_str(), command.data(), nullptr, nullptr, TRUE, CREATE_NO_WINDOW, nullptr,
                            path.parent_path().c_str(), &startup, &info) != FALSE;
    }
    Close(reader);
    Close(writer);
    Close(info.hThread);
    process_ = info.hProcess;
    if (!ok)
        Stop();
    return ok;
}

bool ParserClient::Start(int width, int height, std::wstring* error) {
    if (pending_) {
        *error = L"Scan already in progress";
        return false;
    }
    if (process_ && WaitForSingleObject(process_, 0) != WAIT_TIMEOUT)
        Stop();
    if (!process_ && !Launch()) {
        *error = L"Cannot launch parser / check parser folder";
        return false;
    }
    started_ = GetTickCount64();
    width_ = width;
    height_ = height;
    const auto message =
        std::to_string(++sequence_) + " " + std::to_string(width) + " " + std::to_string(height) + "\n";
    DWORD written = 0;
    if (!WriteFile(input_, message.data(), static_cast<DWORD>(message.size()), &written, nullptr) ||
        written != message.size()) {
        *error = L"ScreenParser request failed";
        Stop();
        return false;
    }
    pending_ = true;
    return true;
}

// Never wait for inference on the window thread. A partial line cannot replace a snapshot.
bool ParserClient::Poll(UiSnapshot* snapshot, std::wstring* error) {
    if (!pending_)
        return false;
    while (true) {
        DWORD available = 0;
        if (GetTickCount64() - started_ > 20000 || buffer_.size() > 128 * 1024 ||
            !PeekNamedPipe(output_, nullptr, 0, nullptr, &available, nullptr)) {
            *error = L"ScreenParser timeout or closed pipe";
            Stop();
            return true;
        }
        if (!available)
            return false;
        char data[8192];
        DWORD read = 0;
        if (!ReadFile(output_, data, std::min<DWORD>(available, sizeof(data)), &read, nullptr) || !read) {
            *error = L"ScreenParser read failed";
            Stop();
            return true;
        }
        buffer_.append(data, read);
        if (buffer_.find('\n') != std::string::npos) {
            pending_ = false;
            if (!DecodeScan(buffer_, sequence_, width_, height_, snapshot, error))
                Stop();
            buffer_.clear();
            return true;
        }
    }
}
} // namespace navshift
