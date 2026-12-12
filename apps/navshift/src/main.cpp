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
        } else if (argument == L"--check") {
            options->check = options->observe = true;
        } else if (argument == L"--observe") {
            options->observe = true;
        } else if (argument == L"--exclusive-8bitdo") {
            options->exclusive = true;
        } else if (argument == L"--start-off") {
            options->start_off = true;
        } else if (argument == L"--start-game") {
            options->start_game = true;
        } else if (argument == L"--controller" && index + 1 < count) {
            std::wstring kind(arguments[++index]);
            if (kind == L"sony")
                options->provider = navshift::Provider::sony;
            else if (kind == L"8bitdo")
                options->provider = navshift::Provider::ultimate;
            else if (kind == L"xbox")
                options->provider = navshift::Provider::xbox;
            else {
                *error = L"Expected xbox, 8bitdo or sony";
                return false;
            }
        } else if (argument == L"--player" && index + 1 < count) {
            std::wstring slot(arguments[++index]);
            if (slot.size() != 1 || slot[0] < L'1' || slot[0] > L'4') {
                *error = L"Expected XInput player number 1 to 4";
                return false;
            }
            options->xbox_slot = slot[0] - L'1';
        } else if (argument == L"--test-gamepad" && index + 2 < count) {
            for (auto* pid : {&options->test_pad_pid, &options->test_game_pid}) {
                const std::wstring_view value(arguments[++index]);
                unsigned long long number = 0;
                for (wchar_t ch : value) {
                    if (ch < L'0' || ch > L'9' || (number = number * 10 + (ch - L'0')) > MAXDWORD) {
                        *error = L"Expected gamepad and game process IDs";
                        return false;
                    }
                }
                if (!number) {
                    *error = L"Expected positive process IDs";
                    return false;
                }
                *pid = static_cast<DWORD>(number);
            }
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
    if (options->test_pad_pid) {
        if (options->exclusive || options->start_off || options->check || options->demo || !options->duration ||
            options->xbox_slot >= 0 || options->provider != navshift::Provider::automatic) {
            *error = L"--test-gamepad requires --duration-ms and no other controller, Off, check or demo option";
            return false;
        }
        options->start_game = true;
    }
    if (options->start_game && (options->start_off || options->check)) {
        *error = L"--start-game cannot be combined with --start-off or --check";
        return false;
    }
    if (options->xbox_slot >= 0) {
        if (options->provider == navshift::Provider::sony || options->provider == navshift::Provider::ultimate) {
            *error = L"--player requires Xbox XInput";
            return false;
        }
        options->provider = navshift::Provider::xbox;
    }
    if (options->exclusive) {
        if (options->provider != navshift::Provider::automatic &&
            options->provider != navshift::Provider::ultimate) {
            *error = L"Exclusive routing requires the 8BitDo Ultimate 2 DirectInput device";
            return false;
        }
        options->provider = navshift::Provider::ultimate;
    }
    if (options->check && (options->demo || options->allow_capture)) {
        *error = L"--check requires live capture exclusion";
        return false;
    }
    if (options->check && !options->duration)
        options->duration = std::chrono::seconds(25);
    return true;
}

void ShowFailure(const std::wstring& message) {
    MessageBoxW(nullptr, message.c_str(), L"Navshift HUD", MB_OK | MB_ICONERROR | MB_SETFOREGROUND);
}

} // namespace

int WINAPI wWinMain(HINSTANCE instance, HINSTANCE, PWSTR, int) {
    HudOptions options;
    std::wstring error;
    if (!ParseOptions(&options, &error)) {
        ShowFailure(error);
        return 2;
    }
    const std::unique_ptr<void, decltype(&CloseHandle)> guard(
        options.observe ? nullptr : CreateMutexW(nullptr, FALSE, L"Local\\Navshift.Interaction"), &CloseHandle);
    if (!options.observe && (!guard || GetLastError() == ERROR_ALREADY_EXISTS)) {
        ShowFailure(L"Cannot start another instance. Check the Navshift tray icon.");
        return 1;
    }
    auto window = navshift::HudWindow::Create(instance, options, &error);
    if (!window) {
        if (!options.observe)
            ShowFailure(error);
        return 1;
    }
    auto scene = options.demo
                     ? navshift::MakeDemoScene(0, 1)
                     : navshift::HudScene{L"NAVSHIFT", L"Waiting for controller", {}, 0, .5F, .5F, false, 1};
    if (!window->SetScene(std::move(scene), &error)) {
        ShowFailure(error);
        return 1;
    }
    return window->Run();
}
