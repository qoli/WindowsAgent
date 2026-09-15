#include "hud_window.h"

#include <shellapi.h>
#include <shlwapi.h>

#include <charconv>
#include <chrono>
#include <memory>
#include <optional>
#include <string>
#include <string_view>

namespace {

using navshift::HudOptions;

bool ParsePositiveMilliseconds(const std::wstring& value, std::chrono::milliseconds* result) {
    if (value.empty()) {
        return false;
    }
    unsigned long long parsed = 0;
    for (const wchar_t character : value) {
        if (character < L'0' || character > L'9') {
            return false;
        }
        parsed = parsed * 10ULL + static_cast<unsigned long long>(character - L'0');
        if (parsed > 86'400'000ULL) {
            return false;
        }
    }
    if (parsed == 0) {
        return false;
    }
    *result = std::chrono::milliseconds(parsed);
    return true;
}

bool ParseOptions(HudOptions* options, std::wstring* error) {
    int count = 0;
    LPWSTR* arguments = CommandLineToArgvW(GetCommandLineW(), &count);
    if (arguments == nullptr) {
        *error = L"CommandLineToArgvW failed";
        return false;
    }
    const std::unique_ptr<wchar_t*, decltype(&LocalFree)> owner(arguments, &LocalFree);
    for (int index = 1; index < count; ++index) {
        const std::wstring_view argument(arguments[index]);
        if (argument == L"--allow-capture") {
            options->allow_capture = true;
        } else if (argument == L"--demo") {
            options->demo = true;
        } else if (argument == L"--duration-ms") {
            if (++index >= count) {
                *error = L"--duration-ms requires a value";
                return false;
            }
            std::chrono::milliseconds duration{};
            if (!ParsePositiveMilliseconds(arguments[index], &duration)) {
                *error = L"--duration-ms must be between 1 and 86400000";
                return false;
            }
            options->duration = duration;
        } else if (argument == L"--log-file") {
            if (++index >= count || arguments[index][0] == L'\0') {
                *error = L"--log-file requires an absolute path";
                return false;
            }
            if (PathIsRelativeW(arguments[index])) {
                *error = L"--log-file must be absolute";
                return false;
            }
            options->log_file = arguments[index];
        } else {
            *error = L"unknown argument: " + std::wstring(argument);
            return false;
        }
    }
    if (!options->demo) {
        *error = L"this milestone requires --demo because no controller or ScreenParser scene source exists yet";
        return false;
    }
    return true;
}

void ShowFailure(const std::wstring& message) {
    MessageBoxW(nullptr, message.c_str(), L"Navshift HUD", MB_OK | MB_ICONERROR | MB_SETFOREGROUND);
}

}  // namespace

int WINAPI wWinMain(HINSTANCE instance, HINSTANCE, PWSTR, int) {
    HudOptions options;
    std::wstring error;
    if (!ParseOptions(&options, &error)) {
        ShowFailure(error);
        return 2;
    }
    auto window = navshift::HudWindow::Create(instance, std::move(options), &error);
    if (!window) {
        ShowFailure(error);
        return 1;
    }
    if (!window->SetScene(navshift::MakeDemoScene(0, 1), &error)) {
        ShowFailure(error);
        return 1;
    }
    return window->Run();
}
