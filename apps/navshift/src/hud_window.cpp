#include "hud_window.h"
#include "hud_hints.h"

#include "controller_input.h"
#include "gamepad_route.h"
#include "cursor_geometry.h"
#include "windows_input.h"
#include "parser_client.h"
#include "private_gamepad.h"

#include <d2d1.h>
#include <dwrite.h>
#include <shellapi.h>

#include <algorithm>
#include <array>
#include <chrono>
#include <cmath>
#include <cstdint>
#include <iomanip>
#include <sstream>
#include <utility>

namespace navshift {
namespace {

constexpr wchar_t kWindowClass[] = L"NavshiftHudWindow";
constexpr UINT_PTR kControllerTimer = 1;
constexpr UINT_PTR kDurationTimer = 2;
constexpr UINT kControllerIntervalMs = 16;
constexpr DWORD kExcludeFromCapture = 0x00000011;

template <typename T> void Release(T*& value) {
    if (value != nullptr) {
        value->Release();
        value = nullptr;
    }
}

std::wstring HResultText(const wchar_t* operation, HRESULT result) {
    std::wostringstream stream;
    stream << operation << L" failed (HRESULT=0x" << std::hex << std::uppercase
           << static_cast<unsigned long>(result) << L")";
    return stream.str();
}

std::string NarrowAscii(const std::wstring& value) {
    std::string result;
    result.reserve(value.size());
    for (const wchar_t character : value) {
        if (character == L'\\' || character == L'\"') {
            result.push_back('\\');
            result.push_back(static_cast<char>(character));
        } else if (character >= 0x20 && character <= 0x7e) {
            result.push_back(static_cast<char>(character));
        } else {
            result.push_back('?');
        }
    }
    return result;
}

D2D1_COLOR_F Color(float red, float green, float blue, float alpha = 1.0F) {
    return D2D1::ColorF(red, green, blue, alpha);
}

} // namespace

class HudWindow::Impl {
  public:
    Impl(HINSTANCE instance, HudOptions options) : instance_(instance), options_(std::move(options)) {}

    ~Impl() {
        if (tray_.hWnd)
            Shell_NotifyIconW(NIM_DELETE, &tray_);
        input_.ReleaseAll();
        if (!input_.Pad().Close())
            Log("pad_detach_failed", "reason", "shutdown");
        controller_.reset();
        route_.Shutdown();
        if (hwnd_ != nullptr) {
            KillTimer(hwnd_, kControllerTimer);
            KillTimer(hwnd_, kDurationTimer);
            DestroyWindow(hwnd_);
            hwnd_ = nullptr;
        }
        DiscardGraphics();
        DiscardBackBuffer();
        if (log_file_ != INVALID_HANDLE_VALUE) {
            CloseHandle(log_file_);
            log_file_ = INVALID_HANDLE_VALUE;
        }
        Release(write_factory_);
        Release(d2d_factory_);
        if (class_registered_) {
            UnregisterClassW(kWindowClass, instance_);
        }
    }

    bool Initialize(std::wstring* error) {
        if (options_.start_off || (options_.exclusive && options_.check))
            controls_.SetMode(Mode::off);
        else if (options_.start_game)
            controls_.SetMode(Mode::game);
        if (!options_.log_file.empty() && !OpenLog(error))
            return false;
        const HRESULT d2d_result = D2D1CreateFactory(D2D1_FACTORY_TYPE_SINGLE_THREADED, &d2d_factory_);
        if (FAILED(d2d_result)) {
            *error = HResultText(L"D2D1CreateFactory", d2d_result);
            return false;
        }
        const HRESULT write_result = DWriteCreateFactory(DWRITE_FACTORY_TYPE_SHARED, __uuidof(IDWriteFactory),
                                                         reinterpret_cast<IUnknown**>(&write_factory_));
        if (FAILED(write_result)) {
            *error = HResultText(L"DWriteCreateFactory", write_result);
            return false;
        }
        WNDCLASSEXW window_class{};
        window_class.cbSize = sizeof(window_class);
        window_class.lpfnWndProc = &WindowProc;
        window_class.hInstance = instance_;
        window_class.hCursor = LoadCursorW(nullptr, IDC_ARROW);
        window_class.lpszClassName = kWindowClass;
        if (RegisterClassExW(&window_class) == 0) {
            *error = L"RegisterClassExW failed: " + std::to_wstring(GetLastError());
            return false;
        }
        class_registered_ = true;

        POINT origin{0, 0};
        const HMONITOR monitor = MonitorFromPoint(origin, MONITOR_DEFAULTTOPRIMARY);
        MONITORINFO monitor_info{};
        monitor_info.cbSize = sizeof(monitor_info);
        if (monitor == nullptr || !GetMonitorInfoW(monitor, &monitor_info)) {
            *error = L"GetMonitorInfoW failed: " + std::to_wstring(GetLastError());
            return false;
        }
        monitor_rect_ = monitor_info.rcMonitor;
        const int width = monitor_rect_.right - monitor_rect_.left;
        const int height = monitor_rect_.bottom - monitor_rect_.top;
        const DWORD extended_style =
            WS_EX_TOPMOST | WS_EX_LAYERED | WS_EX_TRANSPARENT | WS_EX_TOOLWINDOW | WS_EX_NOACTIVATE;
        hwnd_ = CreateWindowExW(extended_style, kWindowClass, L"Navshift HUD", WS_POPUP, monitor_rect_.left,
                                monitor_rect_.top, width, height, nullptr, nullptr, instance_, this);
        if (hwnd_ == nullptr) {
            *error = L"CreateWindowExW failed: " + std::to_wstring(GetLastError());
            return false;
        }
        if (options_.test_pad_pid) {
            Log("private_gamepad", "server", std::to_string(options_.test_pad_pid));
        } else if (!options_.exclusive) {
            controller_ = ControllerInput::Create(hwnd_, options_.provider, options_.xbox_slot, error);
            if (!controller_) {
                return false;
            }
            Log("controller_provider", "product", NarrowAscii(controller_->ProductName()));
        }
        if (!options_.allow_capture && !SetWindowDisplayAffinity(hwnd_, kExcludeFromCapture)) {
            *error =
                L"SetWindowDisplayAffinity(WDA_EXCLUDEFROMCAPTURE) failed: " + std::to_wstring(GetLastError());
            return false;
        }
        if (!CreateBackBuffer(width, height, error) || !CreateGraphics(error)) {
            return false;
        }
        SetWindowPos(hwnd_, HWND_TOPMOST, monitor_rect_.left, monitor_rect_.top, width, height,
                     SWP_NOACTIVATE | (options_.check ? SWP_HIDEWINDOW : SWP_SHOWWINDOW));
        if (!options_.observe) {
            tray_.cbSize = sizeof(tray_);
            tray_.hWnd = hwnd_;
            tray_.uID = 1;
            tray_.uFlags = NIF_ICON | NIF_MESSAGE | NIF_TIP;
            tray_.uCallbackMessage = WM_APP + 1;
            tray_.hIcon = LoadIconW(nullptr, IDI_APPLICATION);
            lstrcpynW(tray_.szTip, L"Navshift  /  View + Menu", 128);
            if (!Shell_NotifyIconW(NIM_ADD, &tray_)) {
                *error = L"Cannot add Navshift tray icon";
                return false;
            }
            Log("tray_ready", "mode",
                controls_.mode() == Mode::off    ? "off"
                : controls_.mode() == Mode::game ? "game"
                                                 : "app");
        }
        Log("hud_started", "capture_visible", options_.allow_capture ? "true" : "false");
        Log("hud_started", "renderer", "direct2d-directwrite-layered-hwnd");
        if (!SetTimer(hwnd_, kControllerTimer, kControllerIntervalMs, nullptr)) {
            *error = L"Controller timer unavailable";
            return false;
        }
        if (options_.duration.has_value()) {
            if (!SetTimer(hwnd_, kDurationTimer, static_cast<UINT>(options_.duration->count()), nullptr)) {
                *error = L"Duration timer unavailable";
                return false;
            }
        }
        return true;
    }

    bool SetScene(HudScene scene, std::wstring* error) {
        std::wstring reason;
        if (!IsValid(scene, &reason)) {
            *error = reason;
            return false;
        }
        scene_ = std::move(scene);
        if (!options_.exclusive)
            ShowMode();
        Log("scene_updated", "revision", std::to_string(scene_->revision));
        return Render(error);
    }

    void RecordInitializationFailure(const std::wstring& error) {
        Log("initialization_failed", "reason", NarrowAscii(error));
    }

    int Run() {
        MSG message{};
        while (true) {
            const BOOL status = GetMessageW(&message, nullptr, 0, 0);
            if (status == 0) {
                Log("hud_stopped", "exit_code", std::to_string(static_cast<int>(message.wParam)));
                return static_cast<int>(message.wParam);
            }
            if (status == -1) {
                Log("hud_failed", "win32_error", std::to_string(GetLastError()));
                return 1;
            }
            TranslateMessage(&message);
            DispatchMessageW(&message);
        }
    }

  private:
    bool OpenLog(std::wstring* error) {
        const std::size_t separator = options_.log_file.find_last_of(L"\\/");
        if (separator == std::wstring::npos || separator == 0) {
            *error = L"--log-file must include an existing absolute parent directory";
            return false;
        }
        const std::wstring parent = options_.log_file.substr(0, separator);
        const DWORD parent_attributes = GetFileAttributesW(parent.c_str());
        if (parent_attributes == INVALID_FILE_ATTRIBUTES || (parent_attributes & FILE_ATTRIBUTE_DIRECTORY) == 0) {
            *error = L"--log-file parent directory must already exist";
            return false;
        }
        log_file_ = CreateFileW(options_.log_file.c_str(), FILE_APPEND_DATA, FILE_SHARE_READ, nullptr, OPEN_ALWAYS,
                                FILE_ATTRIBUTE_NORMAL, nullptr);
        if (log_file_ == INVALID_HANDLE_VALUE) {
            *error = L"open HUD log file failed: " + std::to_wstring(GetLastError());
            return false;
        }

        return true;
    }

    void TrayMenu() {
        if (!input_.ReleaseAll()) {
            PauseOutput(L"Cannot release input before tray menu");
            return;
        }
        if (!input_.Pad().Close()) {
            ProfileFailure(L"Virtual pad detach failed");
            return;
        }
        controls_.Reset();
        ClearTargets();
        observed_ = false;
        HMENU popup = CreatePopupMenu();
        if (!popup)
            return;
        AppendMenuW(popup, MF_STRING, 1, L"App mode");
        AppendMenuW(popup, MF_STRING, 2, L"Game mode");
        AppendMenuW(popup, MF_STRING, 3, L"Off");
        CheckMenuRadioItem(popup, 1, 3, static_cast<UINT>(controls_.mode()) + 1, MF_BYCOMMAND);
        AppendMenuW(popup, MF_SEPARATOR, 0, nullptr);
        AppendMenuW(popup, MF_STRING, 4, L"Quit Navshift");
        POINT point{};
        GetCursorPos(&point);
        tray_open_ = true;
        Log("tray_menu", "state", "open");
        SetForegroundWindow(hwnd_);
        const int selected = TrackPopupMenu(popup, TPM_RETURNCMD | TPM_NONOTIFY | TPM_RIGHTBUTTON, point.x,
                                            point.y, 0, hwnd_, nullptr);
        DestroyMenu(popup);
        tray_open_ = false;
        Log("tray_menu", "command", std::to_string(selected));
        controls_.Reset();
        PostMessageW(hwnd_, WM_NULL, 0, 0);
        if (selected == 4) {
            PostQuitMessage(0);
            return;
        }
        if (selected >= 1 && selected <= 3) {
            controls_.SetMode(static_cast<Mode>(selected - 1));
            ShowMode();
        }
        observed_ = false;
    }

    static LRESULT CALLBACK WindowProc(HWND hwnd, UINT message, WPARAM wparam, LPARAM lparam) {
        Impl* self = reinterpret_cast<Impl*>(GetWindowLongPtrW(hwnd, GWLP_USERDATA));
        if (message == WM_NCCREATE) {
            const auto* create = reinterpret_cast<CREATESTRUCTW*>(lparam);
            self = static_cast<Impl*>(create->lpCreateParams);
            SetWindowLongPtrW(hwnd, GWLP_USERDATA, reinterpret_cast<LONG_PTR>(self));
        }
        switch (message) {
        case WM_APP + 1:
            if (self && (lparam == WM_RBUTTONUP || lparam == WM_LBUTTONUP) && !self->tray_open_)
                self->TrayMenu();
            return 0;
        case WM_NCHITTEST:
            return HTTRANSPARENT;
        case WM_MOUSEACTIVATE:
            return MA_NOACTIVATE;
        case WM_ERASEBKGND:
            return 1;
        case WM_PAINT: {
            PAINTSTRUCT paint{};
            BeginPaint(hwnd, &paint);
            EndPaint(hwnd, &paint);
            if (self != nullptr) {
                std::wstring error;
                if (!self->Render(&error)) {
                    self->Log("render_failed", "reason", NarrowAscii(error));
                    PostQuitMessage(1);
                }
            }
            return 0;
        }
        case WM_TIMER:
            if (self != nullptr && wparam == kControllerTimer && self->scene_.has_value()) {
                std::wstring error;
                if (!self->UpdateController(&error) || (!self->tray_open_ && !self->RefreshHints(&error))) {
                    self->input_.ReleaseAll();
                    if (self->tray_open_)
                        EndMenu();
                    self->Log("controller_failed", "reason", NarrowAscii(error));
                    PostQuitMessage(1);
                }
            } else if (self != nullptr && wparam == kDurationTimer) {
                if (self->tray_open_)
                    EndMenu();
                self->Log("duration_elapsed", "status", "closing");
                PostQuitMessage(self->options_.check ? 2 : 0);
            }
            return 0;
        case WM_DISPLAYCHANGE:
        case WM_DPICHANGED:
            if (self != nullptr) {
                self->Log("display_changed", "message", std::to_string(message));
                std::wstring error;
                if (!self->RefreshMonitor(&error)) {
                    self->Log("display_refresh_failed", "reason", NarrowAscii(error));
                    PostQuitMessage(1);
                }
            }
            return 0;
        case WM_DESTROY:
            PostQuitMessage(0);
            return 0;
        default:
            return DefWindowProcW(hwnd, message, wparam, lparam);
        }
    }

    bool CreateBackBuffer(int width, int height, std::wstring* error) {
        memory_dc_ = CreateCompatibleDC(nullptr);
        if (memory_dc_ == nullptr) {
            *error = L"CreateCompatibleDC failed: " + std::to_wstring(GetLastError());
            return false;
        }
        BITMAPINFO bitmap_info{};
        bitmap_info.bmiHeader.biSize = sizeof(BITMAPINFOHEADER);
        bitmap_info.bmiHeader.biWidth = width;
        bitmap_info.bmiHeader.biHeight = -height;
        bitmap_info.bmiHeader.biPlanes = 1;
        bitmap_info.bmiHeader.biBitCount = 32;
        bitmap_info.bmiHeader.biCompression = BI_RGB;
        bitmap_ = CreateDIBSection(memory_dc_, &bitmap_info, DIB_RGB_COLORS, &bitmap_bits_, nullptr, 0);
        if (bitmap_ == nullptr || bitmap_bits_ == nullptr) {
            *error = L"CreateDIBSection failed: " + std::to_wstring(GetLastError());
            return false;
        }
        SelectObject(memory_dc_, bitmap_);
        pixel_width_ = width;
        pixel_height_ = height;
        return true;
    }

    PixelRect MonitorPixels() const {
        return {monitor_rect_.left, monitor_rect_.top, monitor_rect_.right, monitor_rect_.bottom};
    }

    std::optional<PixelRect> GameBounds() const {
        RECT client{};
        POINT origin{};
        if (!GetClientRect(foreground_, &client) || !ClientToScreen(foreground_, &origin) || client.right <= 0 ||
            client.bottom <= 0)
            return {};
        PixelRect bounds{origin.x, origin.y, origin.x + client.right, origin.y + client.bottom};
        if (bounds.left < monitor_rect_.left || bounds.top < monitor_rect_.top ||
            bounds.right > monitor_rect_.right || bounds.bottom > monitor_rect_.bottom)
            return {};
        return bounds;
    }

    void ClearTargets() {
        if (parser_.Busy())
            parser_.Stop();
        if (scene_ && !options_.demo) {
            scene_->targets.clear();
            scene_->selected_index = 0;
        }
    }

    void ScanError(const std::wstring& message) {
        ClearTargets();
        hints_.Error(GetTickCount64());
        scene_->status = message;
        Log("scan_failed", "reason", NarrowAscii(message));
        if (options_.check)
            PostQuitMessage(3);
    }

    void Scan() {
        if (parser_.Busy())
            return;
        if (options_.demo) {
            *scene_ = MakeDemoScene(0, scene_->revision + 1);
            hints_.ScanFinished(GetTickCount64());
            scene_->status = L"Demo targets reset";
            return;
        }
        ClearTargets();
        if (options_.allow_capture) {
            ScanError(L"Disable --allow-capture for live scans");
            return;
        }
        std::wstring error;
        started_ = GetTickCount64();
        if (!parser_.Start(pixel_width_, pixel_height_, &error)) {
            ScanError(error);
            return;
        }
        scene_->status = L"Scanning desktop…";
        Log("scan_started", "sequence", std::to_string(checks_ + 1));
    }

    bool FinishScan(PixelPoint cursor) {
        UiSnapshot snapshot;
        std::wstring error;
        if (!parser_.Poll(&snapshot, &error))
            return false;
        if (!error.empty()) {
            ScanError(error);
            return true;
        }
        std::vector<HudTarget> targets;
        std::size_t closest = 0;
        double best = INFINITY;
        for (const auto& e : BoxedElements(snapshot)) {
            const auto p = TargetCenter(e.bounds, MonitorPixels());
            const double distance = std::hypot(p.x - cursor.x, p.y - cursor.y);
            if (distance < best) {
                best = distance;
                closest = targets.size();
            }
            targets.push_back({e.id, e.label, e.bounds});
        }
        scene_->targets = std::move(targets);
        scene_->selected_index = closest;
        scene_->anchored = false;
        const auto count = scene_->targets.size();
        hints_.ScanFinished(GetTickCount64());
        const auto elapsed = GetTickCount64() - started_;
        scene_->status = count ? std::to_wstring(count) + L" targets   /   " + std::to_wstring(elapsed) + L" ms"
                               : L"No targets found. Press Y to retry.";
        Log("scan_ms", "elapsed", std::to_string(elapsed));
        Log("targets_ready", "count", std::to_string(count));
        ++checks_;

        return true;
    }

    // A desktop transition can temporarily deny cursor or keyboard access.
    // Drop the failed action, retain the current mode and retry only releases.
    void PauseOutput(const std::wstring& reason) {
        if (!output_paused_) {
            Log("output_paused", "reason", NarrowAscii(reason));
            controls_.Reset();
            dragging_ = false;
            ClearTargets();
            observed_ = false;
            output_warning_ = reason;
            output_warning_until_ = GetTickCount64() + 3000;
            hints_.Error(GetTickCount64());
            output_paused_ = true;
        }
        input_.ReleaseAll();
    }

    void ShowMode() {
        notice_.clear();
        hints_.ModeChanged(controls_.mode(), GetTickCount64());
    }

    bool RouteFailure(DWORD code, std::wstring* error) {
        controls_.SetMode(Mode::off);
        Log("route_failed", "code", std::to_string(code));
        if (options_.check) {
            PostQuitMessage(5);
            return true;
        }
        hints_ = {};
        hints_.Error(GetTickCount64());
        notice_ = code == 19   ? L"Off   /   Controller isolation check failed"
                  : code == 11 ? L"Off   /   Device restart requires administrator rights"
                               : L"Off   /   Check HidHide and 8BitDo   (" + std::to_wstring(code) + L")";
        return Render(error);
    }

    // During the device restart there is no valid DirectInput handle. Suppress
    // mapping until the driver confirms ownership and a fresh device is neutral.
    bool PrepareRoute(bool& ready, std::wstring* error) {
        using State = GamepadRoute::State;
        const bool want = controls_.WantsGamepad();
        const auto old = route_.Current();
        // Do not deliver the menu confirmation press to Steam during handoff.
        if (old == State::owned && !want && controller_ && !options_.check) {
            ControllerState sample;
            if (!release_deadline_)
                release_deadline_ = GetTickCount64() + 1200;
            if (GetTickCount64() < release_deadline_ && controller_->Poll(&sample, error) && sample.buttons)
                return true;
        }
        release_deadline_ = 0;
        if ((old == State::shared && want) || (old == State::owned && !want)) {
            if (!input_.ReleaseAll())
                PauseOutput(L"Cannot release held keys during handoff");
            if (!input_.Pad().Close())
                ProfileFailure(L"Virtual pad detach failed");
            controller_.reset();
            ClearTargets();
            controls_.Rearm();
        }
        const auto state = route_.Update(want);
        const auto now = GetTickCount64();
        if (state != old) {
            Log("gamepad_route", "state",
                state == State::owned       ? "owned"
                : state == State::shared    ? "shared"
                : state == State::acquiring ? "acquiring"
                : state == State::releasing ? "releasing"
                                            : "failed");
            if (state == State::failed) {
                controller_.reset();
                if (!input_.ReleaseAll())
                    PauseOutput(L"Cannot release held keys after route failure");
                return RouteFailure(route_.Error(), error);
            }
            if (state == State::acquiring || state == State::releasing) {
                return Render(error);
            }
            retry_device_ = 0;
            route_deadline_ = now + 4000;
        }
        if (state == State::acquiring || state == State::releasing || state == State::failed)
            return true;
        if (!controller_) {
            if (now < retry_device_)
                return true;
            retry_device_ = now + 250;
            std::wstring device_error;
            const bool exclusive = state == State::owned;
            controller_ = ControllerInput::Create(hwnd_, Provider::ultimate, -1, &device_error, exclusive);
            if (!controller_) {
                if (exclusive && now >= route_deadline_) {
                    Log("exclusive_failed", "reason", NarrowAscii(device_error));
                    return RouteFailure(18, error);
                }
                return true;
            }
            Log("route_device", "device", NarrowAscii(controller_->ProductName()));
            Log("direct_input", "access", exclusive ? "exclusive" : "shared");
            controls_.Rearm();
            if (notice_.empty() && controls_.panel() == Panel::none)
                ShowMode();
            if (!Render(error))
                return false;
        }
        ready = want == (state == State::owned);
        return true;
    }

    // TrackPopupMenu dispatches WM_TIMER in its nested loop. Address key
    // messages to the menu owner so they cannot reach a background game.
    void UpdateTrayMenu(ControllerState pad, ULONGLONG now) {
        const auto actions = controls_.Tick(pad, now, {}, MonitorPixels(), true);
        if (actions.tap == escape) {
            EndMenu();
        } else if (actions.tap) {
            if (!PostMessageW(hwnd_, WM_KEYDOWN, actions.tap, 1))
                Log("tray_key_failed", "error", std::to_string(GetLastError()));
        } else if (!options_.observe && (actions.dx || actions.dy)) {
            POINT point{};
            if (!GetCursorPos(&point)) {
                PauseOutput(L"Cannot read tray menu cursor");
                return;
            }
            const auto target = ClampToScreen({point.x + actions.dx, point.y + actions.dy}, MonitorPixels());
            if (!SetCursorPos(target.x, target.y))
                PauseOutput(L"Cannot move tray menu cursor");
        }
    }

    bool UpdateController(std::wstring* error) {
        if (output_paused_ && !input_.ReleaseAll())
            return true;
        if (options_.exclusive) {
            bool ready = false;
            if (!PrepareRoute(ready, error))
                return false;
            if (!ready)
                return true;
        }
        const auto now = GetTickCount64();
        ControllerState pad;
        if (!options_.test_pad_pid && !options_.exclusive && !connected_ && observed_ && now >= reconnect_ &&
            options_.provider != Provider::xbox) {
            reconnect_ = now + 1500;
            auto next = ControllerInput::Create(hwnd_, options_.provider, options_.xbox_slot, error);
            if (next)
                controller_ = std::move(next);
        }
        bool polled = true;
        if (options_.test_pad_pid)
            pad = private_pad_.Poll(options_.test_pad_pid, now);
        else
            polled = controller_->Poll(&pad, error);
        if (options_.exclusive && (!polled || !pad.connected)) {
            if (options_.check) {
                PostQuitMessage(4);
                return true;
            }
            if (!input_.ReleaseAll())
                PauseOutput(L"Cannot release input after disconnect");
            if (!input_.Pad().Close())
                Log("pad_detach_failed", "reason", "disconnect");
            controller_.reset();
            controls_.SetMode(Mode::off);
            ShowMode();
            ClearTargets();
            connected_ = false;
            Log("controller_connection", "device", "disconnected");
            return Render(error);
        }
        if (!polled)
            return false;
        if (tray_open_) {
            if (!options_.test_pad_pid)
                UpdateTrayMenu(pad, now);
            return true;
        }
        POINT point{};
        if (!GetCursorPos(&point)) {
            if (!output_paused_)
                PauseOutput(L"GetCursorPos failed / " + std::to_wstring(GetLastError()));
            return true;
        }
        if (output_paused_) {
            output_paused_ = false;
            Log("output_rearmed", "state", "waiting_for_neutral");
        }
        PixelPoint cursor{point.x, point.y};
        const auto foreground = GetForegroundWindow();
        DWORD foreground_pid = 0;
        if (foreground)
            GetWindowThreadProcessId(foreground, &foreground_pid);
        if (options_.test_pad_pid && foreground_pid != options_.test_game_pid)
            pad = {};
        bool changed = false;
        if (!observed_ || connected_ != pad.connected || foreground_ != foreground || foreground_pid_ != foreground_pid) {
            if (!input_.ReleaseAll()) {
                PauseOutput(L"Cannot release input on focus change");
                return true;
            }
            controls_.Reset();
            dragging_ = false;
            ClearTargets();
            if (!observed_ || connected_ != pad.connected) {
                Log("controller_connection", "device",
                    pad.connected ? NarrowAscii(PadName()) : "disconnected");
            }
            observed_ = true;
            connected_ = pad.connected;
            foreground_ = foreground;
            foreground_pid_ = foreground_pid;
            game_preview_ = {};
            last_preview_.clear();
            shortcut_guard_ = {};
            win_warning_until_ = 0;
            // Discard help for the old device/profile before choosing a new guide.
            if (controls_.mode() == Mode::game)
                hints_.ModeChanged(Mode::game, now);
            scene_->status = connected_ ? PadName() : L"Connect an Xbox controller";
            if (!input_.Pad().Close())
                ProfileFailure(L"Virtual pad detach failed");
            else if (connected_ && controls_.mode() == Mode::game && foreground_ && foreground_pid_)
                SetGameProfile();
            else
                controls_.game = {};
            changed = true;
        }
        if (options_.check) {
            // Exercise the same device transitions as the tray with injection disabled.
            if (options_.exclusive && controls_.mode() == Mode::off) {
                if (checks_ == 2) {
                    Log("route_check", "result", "returned");
                    PostQuitMessage(0);
                } else {
                    controls_.SetMode(Mode::app);
                }
                return true;
            }
            // Give the independent route_probe process time to sample each
            // mode after the new device is connected, even on a warm GPU.
            if (options_.exclusive) {
                if (!check_until_) {
                    Log("route_check", "mode", controls_.mode() == Mode::app ? "app" : "game");
                    check_until_ = now + 4000;
                }
                if (now < check_until_)
                    return true;
            }
            if (!parser_.Busy())
                Scan();
            if (FinishScan(cursor)) {
                if (!Render(error))
                    return false;
                if (options_.exclusive && checks_ == 1) {
                    controls_.SetMode(Mode::game);
                    check_until_ = 0;
                }
                if (checks_ == 2) {
                    if (!connected_ || scene_->targets.empty())
                        PostQuitMessage(4);
                    else if (options_.exclusive)
                        controls_.SetMode(Mode::off);
                    else
                        PostQuitMessage(0);
                }
            }
            return true;
        }
        if (controls_.mode() == Mode::game && connected_ && !foreground_pid_) {
            controls_.Reset();
            return changed ? Render(error) : true;
        }
        if (controls_.mode() == Mode::game && controls_.game.UsesPad() && connected_ &&
            !options_.observe && controls_.panel() == Panel::none && input_.Pad().Slot() < 0) {
            controls_.Rearm();
            if (!input_.Pad().Poll(error)) {
                ProfileFailure(*error);
                return Render(error);
            }
            if (input_.Pad().Slot() < 0)
                return changed ? Render(error) : true;
            scene_->status = profile_ + L"  /  Xbox " + std::to_wstring(input_.Pad().Slot() + 1);
            Log("pad_output_ready", "player", std::to_string(input_.Pad().Slot() + 1));
            changed = true;
        }
        if (options_.observe) {
            if (changed || !preview_)
                preview_ = cursor;
            cursor = *preview_;
        }
        const bool coh3 = controls_.mode() == Mode::game && controls_.game.coh3;
        const bool trace_coh3 = coh3 && options_.duration && controls_.panel() == Panel::none &&
                                !options_.log_file.empty();
        if ((options_.observe || trace_coh3) && buttons_ != pad.buttons) {
            buttons_ = pad.buttons;
            Log("controller_buttons", "mask", std::to_string(buttons_));
        }
        const auto old_mode = controls_.mode();
        const auto old_panel = controls_.panel();
        const auto old_choice = controls_.selection();
        const bool was_shifted = controls_.shifted();
        const bool was_precise = controls_.precision.has_value();
        const auto bounds = coh3 ? GameBounds() : std::optional{MonitorPixels()};
        const auto old_focus = controls_.focus();
        if (coh3 && old_focus != Coh3Focus::battlefield && bounds != last_bounds_)
            controls_.Reset();
        last_bounds_ = bounds;
        const bool win = controls_.mode() == Mode::game && !options_.observe &&
                         ((GetAsyncKeyState(VK_LWIN) | GetAsyncKeyState(VK_RWIN)) & 0x8000);
        auto actions = controls_.Tick(pad, now, cursor, bounds.value_or(MonitorPixels()), false, win);
        const auto status = controls_.MacroStatus();
        if (status != macro_status_) {
            macro_status_ = status;
            changed = true;
            if (options_.observe || options_.duration)
                Log("macro_status", "active", NarrowAscii(std::wstring(status.begin(), status.end())));
        }
        if (options_.observe && controls_.mode() == Mode::game && controls_.panel() == Panel::none) {
            changed |= game_preview_.Update(actions, now);
            if (controls_.game.mapping && !options_.log_file.empty())
                TracePreview(actions);
        }
        if (!bounds && actions.target) {
            controls_.Reset();
            if (!input_.ReleaseAll())
                PauseOutput(L"Cannot release input after game window moved");
            scene_->status = L"Keep the game on the primary display";
            hints_.Error(now);
            return Render(error);
        }
        if (old_focus != controls_.focus()) {
            changed = true;
            Log("coh3_focus", "area",
                controls_.focus() == Coh3Focus::commands  ? "commands"
                : controls_.focus() == Coh3Focus::minimap ? "minimap"
                                                          : "battlefield");
        }
        if (actions.view_help) {
            hints_.ShowHelp(now);
            Log("guide_requested", "source", "view");
        }
        if (actions.quit) {
            PostQuitMessage(0);
            return true;
        }
        if (old_mode != controls_.mode() || old_panel != controls_.panel()) {
            ClearTargets();
            game_preview_ = {};
            last_preview_.clear();
            if (old_mode != controls_.mode())
                ShowMode();
            else if (controls_.panel() != Panel::none)
                hints_ = {};
            if (!input_.ReleaseAll()) {
                PauseOutput(L"Cannot release input during mode change");
                return true;
            }
            if (!input_.Pad().Close())
                ProfileFailure(L"Virtual pad detach failed");
            else if (controls_.mode() == Mode::game && controls_.panel() == Panel::none &&
                     connected_ && foreground_pid_)
                SetGameProfile();
            else
                scene_->status = L"Y   Scan desktop";
            changed = true;
            Log("mode", "index", std::to_string(static_cast<int>(controls_.mode())));
        }
        if (old_choice != controls_.selection() || was_precise != controls_.precision.has_value() ||
            was_shifted != controls_.shifted())
            changed = true;
        const bool clicking = controls_.mode() == Mode::app && !actions.held.empty();
        const bool clicked = dragging_ && !clicking;
        dragging_ = clicking;
        if (controls_.mode() == Mode::app && (actions.invalidate || clicked)) {
            ClearTargets();
            scene_->status = L"Y   Scan desktop";
            changed = true;
        }
        if (actions.scan && !clicking) {
            Scan();
            changed = true;
        }
        if (FinishScan(cursor))
            changed = true;
        bool warp = false;
        if (actions.direction && !scene_->targets.empty()) {
            scene_->pointer_x = NormalizeScreenX(cursor.x, MonitorPixels());
            scene_->pointer_y = NormalizeScreenY(cursor.y, MonitorPixels());
            const auto next =
                MoveSelection(*scene_, *actions.direction, static_cast<float>(pixel_width_) / pixel_height_);
            if (!scene_->anchored || next != scene_->selected_index) {
                scene_->anchored = true;
                scene_->selected_index = next;
                cursor = TargetCenter(scene_->targets[next].bounds, MonitorPixels());
                scene_->status = scene_->targets[next].label;
                warp = true;
                Log("selected", "target", NarrowAscii(scene_->targets[next].id));
            }
        }
        if (actions.target) {
            cursor = *actions.target;
            warp = true;
        } else if (actions.center) {
            scene_->anchored = false;
            cursor = TargetCenter({0, 0, 1, 1}, bounds.value_or(MonitorPixels()));
            warp = true;
        } else if (actions.dx || actions.dy) {
            scene_->anchored = false;
            cursor = ClampToScreen({cursor.x + actions.dx, cursor.y + actions.dy},
                                   controls_.precision.value_or(bounds.value_or(MonitorPixels())));
            warp = true;
        }
        if (options_.observe)
            preview_ = cursor;
        if (warp)
            changed = true;
        DWORD current_pid = 0;
        if (foreground)
            GetWindowThreadProcessId(foreground, &current_pid);
        if (!options_.observe && foreground && current_pid && foreground_pid_ == current_pid &&
            GetForegroundWindow() == foreground) {
            if (controls_.mode() == Mode::game) {
                if (shortcut_guard_.Filter(actions, win) || actions.macro_blocked) {
                    Log("game_shortcut_blocked", "modifier", "Win");
                    win_warning_until_ = now + 3000;
                    hints_.Error(now);
                    changed = true;
                }
            } else {
                shortcut_guard_ = {};
                win_warning_until_ = 0;
            }
            if (connected_ && controls_.mode() == Mode::app && now >= next_cursor_check_) {
                next_cursor_check_ = now + 200;
                CURSORINFO info{};
                info.cbSize = sizeof(info);
                if (GetCursorInfo(&info)) {
                    const auto result = input_.WakeAppCursor(info, MonitorPixels());
                    if (result == WindowsInput::WakeResult::failed) {
                        next_cursor_check_ = now + 2000;
                        Log("cursor_wake", "error", std::to_string(GetLastError()));
                    } else if (result == WindowsInput::WakeResult::sent) {
                        Log("cursor_wake", "result", "sent");
                    }
                }
            }
            const bool protect = controls_.mode() == Mode::game && controls_.game.mapping &&
                                 controls_.panel() == Panel::none;
            if (!input_.Apply(actions, error, warp ? std::optional{cursor} : std::nullopt, protect)) {
                PauseOutput(*error);
                return true;
            }
            if (controls_.mode() == Mode::app && actions.app_shortcut != AppShortcut::none)
                RunAppShortcut(actions.app_shortcut, now);
            if (trace_coh3 && actions.target)
                Log("coh3_pointer", "position", std::to_string(cursor.x) + "," + std::to_string(cursor.y));
            if (trace_coh3 && actions.held != traced_keys_) {
                std::string keys;
                for (int key : actions.held)
                    keys += (keys.empty() ? "" : ",") + std::to_string(key == game_control ? control : key);
                Log("coh3_output", "held", keys);
                traced_keys_ = actions.held;
            } else if (!trace_coh3)
                traced_keys_.clear();
        } else if (!options_.observe) {
            controls_.Reset();
            observed_ = false;
            if (!input_.ReleaseAll()) {
                PauseOutput(L"Cannot release input without foreground");
                return true;
            }
        }
        const float px = NormalizeScreenX(cursor.x, MonitorPixels()),
                    py = NormalizeScreenY(cursor.y, MonitorPixels());
        if (connected_ && (controls_.mode() == Mode::app || controls_.precision ||
                           controls_.focus() != Coh3Focus::battlefield) &&
            (scene_->pointer_x != px || scene_->pointer_y != py))
            changed = true;
        scene_->pointer_visible = connected_;
        scene_->pointer_x = px;
        scene_->pointer_y = py;
        if (changed) {
            ++scene_->revision;
            return Render(error);
        }
        return true;
    }

    std::wstring PadName() const {
        return options_.test_pad_pid ? L"WindowsAgent / private Xbox" : controller_->ProductName();
    }

    void RunAppShortcut(AppShortcut shortcut, std::uint64_t now) {
        // Read on demand so editing the profile never requires restarting the tray process.
        AppShortcuts config;
        std::wstring error;
        const bool switching = shortcut == AppShortcut::task_switcher;
        if (LoadAppShortcuts(&config, &error)) {
            const auto& keys = switching ? config.task_switcher : config.start_menu;
            if (keys.empty() || GetForegroundWindow() != foreground_)
                return;
            if (input_.PressShortcut(keys, &error)) {
                Log("app_shortcut", "action", switching ? "task_switcher" : "start_menu");
                return;
            }
            if (!input_.ReleaseAll())
                PauseOutput(error);
        }
        scene_->status = error;
        hints_.Error(now);
        Log("app_shortcut_failed", "reason", NarrowAscii(error));
    }

    void TracePreview(const Actions& actions) {
        std::string state;
        for (int key : actions.held)
            state += std::to_string(key == game_control ? control : key) + ",";
        const auto& pad = actions.pad;
        state += "/pad=" + std::to_string(pad.buttons) + "," + std::to_string(pad.lx) + "," +
                 std::to_string(pad.ly) + "," + std::to_string(pad.rx) + "," + std::to_string(pad.ry) +
                 "/triggers=" + std::to_string(pad.left_trigger) + "," + std::to_string(pad.right_trigger) +
                 "/wheel=" + std::to_string(actions.wheel) + "/move=" + std::to_string(actions.dx) +
                 "," + std::to_string(actions.dy);
        if (last_preview_ != state) {
            Log("game_preview", "output", state);
            last_preview_ = std::move(state);
        }
    }

    void ProfileFailure(const std::wstring& error) {
        controls_.SetMode(Mode::off);
        controls_.game = {};
        notice_ = L"Off  /  " + error;
        hints_.Error(GetTickCount64());
        Log("profile_error", "reason", NarrowAscii(error));
    }

    void SetGameProfile() {
        std::wstring error;
        if (!LoadGameProfile(foreground_, &controls_.game, &profile_, &error)) {
            ProfileFailure(error);
            return;
        }
        const bool attach = controls_.game.UsesPad() && !options_.observe;
        if (attach && !input_.Pad().Open(AppDirectory() / L"ViGEmClient.dll", options_.vigem_sha256,
                                         controller_ ? controller_->XboxSlot() : -1, &error)) {
            ProfileFailure(error);
            return;
        }
        scene_->status = attach ? L"Connecting Xbox output…" :
                         controls_.game.coh3 ? L"Company of Heroes 3    /    Y  Commands" : profile_;
        Log("game_profile", "name", NarrowAscii(profile_));
    }

    void DiscardBackBuffer() {
        if (memory_dc_ != nullptr) {
            DeleteDC(memory_dc_);
            memory_dc_ = nullptr;
        }
        if (bitmap_ != nullptr) {
            DeleteObject(bitmap_);
            bitmap_ = nullptr;
        }
        bitmap_bits_ = nullptr;
        pixel_width_ = 0;
        pixel_height_ = 0;
    }

    bool RefreshMonitor(std::wstring* error) {
        POINT origin{0, 0};
        const HMONITOR monitor = MonitorFromPoint(origin, MONITOR_DEFAULTTOPRIMARY);
        MONITORINFO monitor_info{};
        monitor_info.cbSize = sizeof(monitor_info);
        if (monitor == nullptr || !GetMonitorInfoW(monitor, &monitor_info)) {
            *error = L"GetMonitorInfoW failed after display change: " + std::to_wstring(GetLastError());
            return false;
        }
        const RECT next = monitor_info.rcMonitor;
        const int width = next.right - next.left;
        const int height = next.bottom - next.top;
        if (width <= 0 || height <= 0) {
            *error = L"primary monitor reported empty bounds after display change";
            return false;
        }
        controls_.Reset();
        ClearTargets();
        if (!input_.ReleaseAll())
            PauseOutput(L"Cannot release input after display change");
        monitor_rect_ = next;
        DiscardGraphics();
        DiscardBackBuffer();
        if (!CreateBackBuffer(width, height, error) || !CreateGraphics(error)) {
            return false;
        }
        SetWindowPos(hwnd_, HWND_TOPMOST, next.left, next.top, width, height,
                     SWP_NOACTIVATE | (options_.check ? SWP_HIDEWINDOW : SWP_SHOWWINDOW));
        return Render(error);
    }

    bool CreateGraphics(std::wstring* error) {
        D2D1_RENDER_TARGET_PROPERTIES properties = D2D1::RenderTargetProperties(
            D2D1_RENDER_TARGET_TYPE_DEFAULT,
            D2D1::PixelFormat(DXGI_FORMAT_B8G8R8A8_UNORM, D2D1_ALPHA_MODE_PREMULTIPLIED));
        dpi_ = static_cast<float>(GetDpiForWindow(hwnd_));
        properties.dpiX = dpi_;
        properties.dpiY = dpi_;
        HRESULT result = d2d_factory_->CreateDCRenderTarget(&properties, &render_target_);
        if (FAILED(result)) {
            *error = HResultText(L"CreateDCRenderTarget", result);
            return false;
        }
        const RECT target_rect{0, 0, pixel_width_, pixel_height_};
        result = render_target_->BindDC(memory_dc_, &target_rect);
        if (FAILED(result)) {
            *error = HResultText(L"ID2D1DCRenderTarget::BindDC", result);
            return false;
        }
        if (!CreateBrush(Color(0.035F, 0.055F, 0.09F, 0.88F), &panel_brush_, error) ||
            !CreateBrush(Color(0.20F, 0.88F, 0.95F, 0.18F), &target_fill_brush_, error) ||
            !CreateBrush(Color(0.20F, 0.88F, 0.95F, 0.90F), &target_stroke_brush_, error) ||
            !CreateBrush(Color(1.0F, 0.76F, 0.23F, 0.28F), &selected_fill_brush_, error) ||
            !CreateBrush(Color(1.0F, 0.76F, 0.23F, 1.0F), &selected_stroke_brush_, error) ||
            !CreateBrush(Color(0.93F, 0.97F, 1.0F, 1.0F), &primary_text_brush_, error) ||
            !CreateBrush(Color(0.58F, 0.68F, 0.79F, 1.0F), &secondary_text_brush_, error)) {
            return false;
        }
        result = write_factory_->CreateTextFormat(L"Segoe UI Variable Display", nullptr,
                                                  DWRITE_FONT_WEIGHT_SEMI_BOLD, DWRITE_FONT_STYLE_NORMAL,
                                                  DWRITE_FONT_STRETCH_NORMAL, 18.0F, L"en-us", &label_format_);
        if (FAILED(result)) {
            result = write_factory_->CreateTextFormat(L"Segoe UI", nullptr, DWRITE_FONT_WEIGHT_SEMI_BOLD,
                                                      DWRITE_FONT_STYLE_NORMAL, DWRITE_FONT_STRETCH_NORMAL, 18.0F,
                                                      L"en-us", &label_format_);
        }
        if (FAILED(result)) {
            *error = HResultText(L"CreateTextFormat(label)", result);
            return false;
        }
        result = write_factory_->CreateTextFormat(L"Segoe UI Variable Text", nullptr, DWRITE_FONT_WEIGHT_NORMAL,
                                                  DWRITE_FONT_STYLE_NORMAL, DWRITE_FONT_STRETCH_NORMAL, 15.0F,
                                                  L"en-us", &hint_format_);
        if (FAILED(result)) {
            result = write_factory_->CreateTextFormat(L"Segoe UI", nullptr, DWRITE_FONT_WEIGHT_NORMAL,
                                                      DWRITE_FONT_STYLE_NORMAL, DWRITE_FONT_STRETCH_NORMAL, 15.0F,
                                                      L"en-us", &hint_format_);
        }
        if (FAILED(result)) {
            *error = HResultText(L"CreateTextFormat(hint)", result);
            return false;
        }
        label_format_->SetTextAlignment(DWRITE_TEXT_ALIGNMENT_LEADING);
        label_format_->SetParagraphAlignment(DWRITE_PARAGRAPH_ALIGNMENT_CENTER);
        label_format_->SetWordWrapping(DWRITE_WORD_WRAPPING_NO_WRAP);
        hint_format_->SetTextAlignment(DWRITE_TEXT_ALIGNMENT_CENTER);
        hint_format_->SetParagraphAlignment(DWRITE_PARAGRAPH_ALIGNMENT_CENTER);
        hint_format_->SetWordWrapping(DWRITE_WORD_WRAPPING_NO_WRAP);
        Log("graphics_created", "dpi", std::to_string(static_cast<unsigned>(dpi_)));
        return true;
    }

    bool CreateBrush(const D2D1_COLOR_F& color, ID2D1SolidColorBrush** brush, std::wstring* error) {
        const HRESULT result = render_target_->CreateSolidColorBrush(color, brush);
        if (FAILED(result)) {
            *error = HResultText(L"CreateSolidColorBrush", result);
            return false;
        }
        return true;
    }

    void DiscardGraphics() {
        Release(hint_format_);
        Release(label_format_);
        Release(secondary_text_brush_);
        Release(primary_text_brush_);
        Release(selected_stroke_brush_);
        Release(selected_fill_brush_);
        Release(target_stroke_brush_);
        Release(target_fill_brush_);
        Release(panel_brush_);
        Release(render_target_);
    }

    void PanelBox(float x, float y, float w, float h, float radius, ID2D1Brush* brush, float opacity = 1.F) {
        brush->SetOpacity(opacity);
        render_target_->FillRoundedRectangle(D2D1::RoundedRect(D2D1::RectF(x, y, x + w, y + h), radius, radius),
                                             brush);
        brush->SetOpacity(1.F);
    }

    static constexpr float badge_margin = 16, badge_width = 76, badge_height = 28;
    static constexpr float beside_badge = badge_margin + badge_width + 6;

    void DrawControls(float w, float h) {
        const bool keyboard = controls_.panel() == Panel::keyboard;
        const int rows = keyboard ? Controls::keyboard_rows : 5;
        const float width = std::min(keyboard ? 760.F : 406.F, w - 32);
        const float x = (w - width) / 2;
        if (x < beside_badge && controls_.mode() != Mode::off)
            h -= badge_height + 6;
        const float row = std::min(keyboard ? 40.F : 46.F, (h - 136.F) / rows);
        const float height = rows * row + 104;
        const float y = keyboard ? h - height - 16 : (h - height) / 2;
        PanelBox(x, y, width, height, 19, panel_brush_);
        const auto heading = controls_.mode() == Mode::game ? L"Game keyboard    /    Hold A to hold a key"
                                                            : L"Keyboard    /    Type into the active window";
        DrawText(keyboard ? heading : L"Navshift   /   Controller mode",
                 D2D1::RectF(x + 22, y + 8, x + width - 12, y + 49), label_format_, primary_text_brush_);
        const wchar_t* modes[]{L"App     ·     Desktop navigation", L"Game     ·     Mouse & hotkeys",
                               L"Off     ·     Standard gamepad",
                               controls_.mode() == Mode::off ? L"Keyboard   /   Enable App or Game first"
                                                             : L"Keyboard",
                               L"Quit Navshift"};
        const int cols = keyboard ? Controls::keyboard_columns : 1;
        const float cell = (width - 32) / cols;
        for (int i = 0; i < rows * cols; ++i) {
            const float left = x + 16 + i % cols * cell, top = y + 50 + i / cols * row;
            const bool selected = i == controls_.selection();
            PanelBox(left + 2, top + 2, cell - 4, row - 4, 8,
                     selected ? selected_fill_brush_ : target_fill_brush_);
            const auto rect = D2D1::RectF(left + 2, top + 2, left + cell - 2, top + row - 2);
            if (selected)
                render_target_->DrawRoundedRectangle(D2D1::RoundedRect(rect, 8, 8), selected_stroke_brush_, 2);
            const auto key = keyboard ? controls_.KeyboardKey(i) : Keycap{modes[i], 0};
            auto brush = keyboard && !key.text ? target_stroke_brush_ : primary_text_brush_;
            DrawText(key.label, rect, hint_format_, selected ? selected_stroke_brush_ : brush);
        }
        DrawText(keyboard ? L"A  Key    LS  Esc    RB  Enter    Y  Space    X  Bksp    LB  Shift    B  Close"
                          : L"D-pad  Move      A  Select      B  Close",
                 D2D1::RectF(x + 4, y + height - 51, x + width - 4, y + height - 3), hint_format_,
                 secondary_text_brush_);
    }

    void DrawModeBadge(float height) {
        const auto mode = controls_.mode();
        const auto label = ModeBadgeLabel(mode);
        if (!label)
            return;
        auto* accent = mode == Mode::game ? selected_stroke_brush_ : target_stroke_brush_;
        const float x = badge_margin, y = height - badge_margin - badge_height;
        PanelBox(x, y, badge_width, badge_height, 14, panel_brush_);
        render_target_->FillEllipse(D2D1::Ellipse(D2D1::Point2F(x + 13, y + 14), 4, 4), accent);
        DrawText(label, D2D1::RectF(x + 20, y, x + 70, y + badge_height), hint_format_, primary_text_brush_);
    }

    void DrawMappingGuide(float width, float height, float opacity) {
        const auto& mapping = *controls_.game.mapping;
        const auto& guide = mapping.guide[controls_.ActiveLayer()];
        const float w = std::min(820.F, width - 32);
        const float x = (width - w) / 2;
        const std::size_t columns = w >= 650 ? 3 : w >= 400 ? 2 : 1;
        const float cell = (w - 24) / static_cast<float>(columns);
        const std::size_t rows = std::min<std::size_t>(6, (guide.size() + columns - 1) / columns);
        std::wstring caption = controls_.ActiveLayer() ? L"Hold layer    /    Release to return"
                          : controls_.game.coh3 ? L"Y  Commands    View + ←  Minimap    View + Menu  Modes"
                                                : L"View  Stop macros & show controls    /    View + Menu  Modes";
        if (guide.size() > rows * columns)
            caption += L"    /    +" + std::to_wstring(guide.size() - rows * columns) + L" in profile";
        const float h = 46.F + 28.F * static_cast<float>(rows);
        // Keep the lower game HUD and preview history clear. Move the guide
        // below the pointer only when it would cover the current target.
        const float upper_y = std::max(0.F, std::min(84.F, height - h - 54));
        const float pointer = scene_->pointer_y * height;
        const bool overlaps = pointer > upper_y - 16 && pointer < upper_y + h + 16;
        const float y = overlaps ? std::max(upper_y, height - h - 54) : upper_y;
        PanelBox(x, y, w, h, 15, panel_brush_, opacity);
        for (std::size_t i = 0; i < std::min(guide.size(), rows * columns); ++i) {
            const float left = x + 12 + cell * static_cast<float>(i % columns);
            const float top = y + 10 + 28.F * static_cast<float>(i / columns);
            const auto& [button, label] = guide[i];
            const float split = left + std::min(cell * .55F, 15.F + 8.F * static_cast<float>(button.size()));
            DrawText(button, D2D1::RectF(left, top, split, top + 28), hint_format_, selected_stroke_brush_, opacity);
            DrawText(label, D2D1::RectF(split + 4, top, left + cell - 6, top + 28), hint_format_, primary_text_brush_, opacity);
        }
        DrawText(caption, D2D1::RectF(x + 12, y + h - 35, x + w - 12, y + h - 3), hint_format_,
                 secondary_text_brush_, opacity);
    }

    void DrawScene(float width, float height, HintOpacity hints) {
        const auto state = route_.Current();
        if (state == GamepadRoute::State::acquiring || state == GamepadRoute::State::releasing) {
            PanelBox(16, 16, 460, 50, 12, panel_brush_);
            DrawText(state == GamepadRoute::State::acquiring ? L"Connecting controller to Navshift…"
                                                             : L"Returning controller to Steam…",
                     D2D1::RectF(20, 16, 472, 66), hint_format_, primary_text_brush_);
            return;
        }
        if (controls_.panel() != Panel::none) {
            DrawModeBadge(height);
            DrawControls(width, height);
            return;
        }

        const float status = hints.status;
        if (controls_.mode() == Mode::off) {
            if (status > 0) {
                const float size = notice_.empty() ? 220.F : std::min(width - 32.F, 720.F);
                PanelBox(16, 16, size, 50, 12, panel_brush_, status);
                DrawText(notice_.empty() ? L"NAVSHIFT    /    OFF" : notice_, D2D1::RectF(20, 16, size + 12, 66),
                         hint_format_, primary_text_brush_, status);
            }
            return;
        }

        const bool game = controls_.mode() == Mode::game;
        const bool near_top_left = scene_->pointer_y < .16F && scene_->pointer_x < .55F;
        if (status > 0) {
            const bool game_shortcuts =
                game && controls_.game.keys[11] == escape && controls_.game.keys[12] == space;
            const float x = near_top_left ? beside_badge : 16.F;
            const bool output_warning = GetTickCount64() < output_warning_until_;
            const float size = std::min(output_warning ? 550.F : game ? (game_shortcuts ? 340.F : 300.F) : 420.F,
                                        width - x - 16);
            const float y = near_top_left ? height - 74 : 16;
            PanelBox(x, y, size, 58, 14, panel_brush_, status);
            std::wstring heading = options_.demo ? L"NAVSHIFT    /    DEMO" : L"NAVSHIFT";
            if (options_.observe)
                heading += L"    /    PREVIEW";
            else if (game_shortcuts)
                heading += L"    LS  Esc    RS  Space";
            else if (!game)
                heading += L"    View + RB  Switch    Menu  Start";
            DrawText(heading, D2D1::RectF(x + 16, y + 3, x + size - 8, y + 31), label_format_, target_stroke_brush_,
                     status);
            const bool win_warning = game && GetTickCount64() < win_warning_until_;
            DrawText(output_warning ? output_warning_ : win_warning ? L"Release Win and retry" : scene_->status,
                     D2D1::RectF(x + 6, y + 29, x + size - 6, y + 53), hint_format_, primary_text_brush_, status);
        }

        if (!game) {
            for (std::size_t i = 0; i < scene_->targets.size(); ++i) {
                const auto& target = scene_->targets[i];
                const auto& b = target.bounds;
                auto rect = D2D1::RectF(b.left * width, b.top * height, b.right * width, b.bottom * height);
                const bool selected = scene_->anchored && i == scene_->selected_index;
                const float radius =
                    std::min({8.F, (rect.right - rect.left) * .2F, (rect.bottom - rect.top) * .2F});
                auto rounded = D2D1::RoundedRect(rect, radius, radius);
                if (selected || options_.demo)
                    render_target_->FillRoundedRectangle(rounded,
                                                         selected ? selected_fill_brush_ : target_fill_brush_);
                render_target_->DrawRoundedRectangle(
                    rounded, selected ? selected_stroke_brush_ : target_stroke_brush_, selected ? 3.F : 1.F);
                if (options_.demo)
                    DrawText(target.label, rect, hint_format_, primary_text_brush_);
            }
        }
        if (const auto label = controls_.MacroStatus(); game && (options_.observe || !label.empty())) {
            std::wstring active = options_.observe ? game_preview_.Text() : L"";
            if (!label.empty()) {
                if (!active.empty())
                    active += L"    /    ";
                active.append(label.begin(), label.end());
            }
            const float w = std::min(width - beside_badge - 16, 56.F + 9.F * static_cast<float>(active.size()));
            if (w > 44) {
                const float y = height - badge_margin - badge_height;
                PanelBox(beside_badge, y, w, badge_height, 14, panel_brush_);
                DrawText(active, D2D1::RectF(beside_badge + 8, y, beside_badge + w - 8, y + badge_height),
                         hint_format_, selected_stroke_brush_);
            }
        }
        const auto focus = controls_.focus();
        if (focus != Coh3Focus::battlefield) {
            const bool map = focus == Coh3Focus::minimap;
            const float w = std::min(440.F, width - 30), x = (width - w) / 2;
            const float y = status > 0 && x < 446 ? 84.F : 16.F;
            PanelBox(x, y, w, 42, 14, panel_brush_);
            DrawText(map ? L"Map    Left stick  Aim    A  Look    LT  Order    B  Back"
                         : L"Commands    D-pad  Move    A  Select    B  Back",
                     D2D1::RectF(x, y, x + w, y + 42), hint_format_, primary_text_brush_);
        } else if (game && controls_.game.mapping &&
                   (controls_.ActiveLayer() || (hints.guide > 0 && !controls_.game.mapping->guide[0].empty()))) {
            DrawMappingGuide(width, height, controls_.ActiveLayer() ? 1.F : hints.guide);
        } else if (const float guide = hints.guide; guide > 0) {
            const float w = std::min(720.F, width - 30), x = (width - w) / 2;
            const bool raise_guide = near_top_left || x < beside_badge;
            const float y = scene_->pointer_y > .88F ? 84.F : (raise_guide ? height - 122 : height - 60);
            const auto text =
                game && controls_.game.coh3
                    ? L"Y  Commands    View + ←  Minimap    View + ↑ / ↓  Idle units    View + →  Map"
                : game
                    ? L"Left stick  Pointer    View + Right stick  Zoom    LB  Precision    View + Menu  Modes"
                    : L"Y  Scan    D-pad  Jump    A / B  Click    X  Type    LB  Precision    View + Menu  Modes";
            PanelBox(x, y, w, 42, 14, panel_brush_, guide);
            DrawText(text, D2D1::RectF(x, y, x + w, y + 42), hint_format_, primary_text_brush_, guide);
        }
        DrawModeBadge(height);
        if (controls_.precision) {
            const auto& r = *controls_.precision;
            const auto screen = MonitorPixels();
            auto rect = D2D1::RectF(
                NormalizeScreenX(r.left, screen) * width, NormalizeScreenY(r.top, screen) * height,
                NormalizeScreenX(r.right, screen) * width, NormalizeScreenY(r.bottom, screen) * height);
            render_target_->DrawRoundedRectangle(D2D1::RoundedRect(rect, 12, 12), selected_stroke_brush_, 2);
        }
        if (scene_->pointer_visible && (!game || options_.observe || controls_.precision ||
                                       focus != Coh3Focus::battlefield)) {
            auto pointer = D2D1::Point2F(scene_->pointer_x * width, scene_->pointer_y * height);
            render_target_->DrawEllipse(D2D1::Ellipse(pointer, 13, 13), panel_brush_, 4);
            render_target_->DrawEllipse(D2D1::Ellipse(pointer, 13, 13), selected_stroke_brush_, 2);
        }
    }

    HintOpacity VisibleHints() const {
        const auto state = route_.Current();
        if (controls_.panel() != Panel::none || state == GamepadRoute::State::acquiring ||
            state == GamepadRoute::State::releasing)
            return {};
        return hints_.At(GetTickCount64(), parser_.Busy());
    }

    // Timers must erase the last frame even with an idle pad or no device.
    bool RefreshHints(std::wstring* error) { return VisibleHints() == drawn_hints_ || Render(error); }

    bool Render(std::wstring* error) {
        if (!scene_.has_value() || render_target_ == nullptr) {
            return true;
        }
        const RECT target_rect{0, 0, pixel_width_, pixel_height_};
        HRESULT result = render_target_->BindDC(memory_dc_, &target_rect);
        if (FAILED(result)) {
            *error = HResultText(L"ID2D1DCRenderTarget::BindDC", result);
            return false;
        }
        const float scale = dpi_ / 96.0F;
        const float width = static_cast<float>(pixel_width_) / scale;
        const float height = static_cast<float>(pixel_height_) / scale;
        render_target_->BeginDraw();
        render_target_->Clear(Color(0.0F, 0.0F, 0.0F, 0.0F));
        render_target_->SetAntialiasMode(D2D1_ANTIALIAS_MODE_PER_PRIMITIVE);
        render_target_->SetTextAntialiasMode(D2D1_TEXT_ANTIALIAS_MODE_GRAYSCALE);

        const auto next = VisibleHints();
        DrawScene(width, height, next);

        result = render_target_->EndDraw();
        if (result == D2DERR_RECREATE_TARGET) {
            DiscardGraphics();
            Log("graphics_recreate", "reason", "D2DERR_RECREATE_TARGET");
            if (!CreateGraphics(error)) {
                return false;
            }
            return Render(error);
        }
        if (FAILED(result)) {
            *error = HResultText(L"ID2D1RenderTarget::EndDraw", result);
            return false;
        }

        POINT source{0, 0};
        POINT destination{monitor_rect_.left, monitor_rect_.top};
        SIZE size{pixel_width_, pixel_height_};
        BLENDFUNCTION blend{AC_SRC_OVER, 0, 255, AC_SRC_ALPHA};
        if (!UpdateLayeredWindow(hwnd_, nullptr, &destination, &size, memory_dc_, &source, 0, &blend, ULW_ALPHA)) {
            *error = L"UpdateLayeredWindow failed: " + std::to_wstring(GetLastError());
            return false;
        }
        if ((next.status > 0) != (drawn_hints_.status > 0))
            Log("status_hint", "visible", next.status > 0 ? "true" : "false");
        if ((next.guide > 0) != (drawn_hints_.guide > 0))
            Log("guide_hint", "visible", next.guide > 0 ? "true" : "false");
        drawn_hints_ = next;
        Log("frame_presented", "revision", std::to_string(scene_->revision));
        return true;
    }

    void DrawText(const std::wstring& text, const D2D1_RECT_F& bounds, IDWriteTextFormat* format,
                  ID2D1Brush* brush, float opacity = 1.F) {
        brush->SetOpacity(opacity);
        render_target_->DrawTextW(text.c_str(), static_cast<UINT32>(text.size()), format, bounds, brush,
                                  D2D1_DRAW_TEXT_OPTIONS_CLIP, DWRITE_MEASURING_MODE_NATURAL);
        brush->SetOpacity(1.F);
    }

    void Log(const std::string& event, const std::string& key, const std::string& value) {
        if (log_file_ == INVALID_HANDLE_VALUE) {
            return;
        }
        const auto now = std::chrono::system_clock::now();
        const auto milliseconds =
            std::chrono::duration_cast<std::chrono::milliseconds>(now.time_since_epoch()).count();
        std::ostringstream line;
        line << "{\"timestampUnixMs\":" << milliseconds << ",\"event\":\"" << event << "\",\"" << key << "\":\""
             << value << "\"}\r\n";
        const std::string bytes = line.str();
        DWORD written = 0;
        if (!WriteFile(log_file_, bytes.data(), static_cast<DWORD>(bytes.size()), &written, nullptr) ||
            written != bytes.size()) {
            OutputDebugStringW(L"Navshift failed to append its HUD log\n");
        }
    }

    HINSTANCE instance_ = nullptr;
    HudOptions options_;
    bool class_registered_ = false;
    HWND hwnd_ = nullptr;
    RECT monitor_rect_{};
    int pixel_width_ = 0;
    int pixel_height_ = 0;
    float dpi_ = 96.0F;
    HDC memory_dc_ = nullptr;
    HBITMAP bitmap_ = nullptr;
    void* bitmap_bits_ = nullptr;
    HANDLE log_file_ = INVALID_HANDLE_VALUE;
    std::optional<HudScene> scene_;
    std::unique_ptr<ControllerInput> controller_;
    GamepadRoute route_;
    ULONGLONG release_deadline_ = 0;
    ULONGLONG retry_device_ = 0, route_deadline_ = 0;
    HudHints hints_;
    HintOpacity drawn_hints_;
    std::wstring notice_;
    Controls controls_;
    PrivateGamepad private_pad_;
    std::optional<PixelRect> last_bounds_;
    WindowsInput input_;
    std::vector<int> traced_keys_;
    GameShortcutGuard shortcut_guard_;
    std::uint64_t win_warning_until_ = 0;
    ParserClient parser_;
    NOTIFYICONDATAW tray_{};
    bool tray_open_ = false;
    std::uint64_t next_cursor_check_ = 0;
    HWND foreground_ = nullptr;
    DWORD foreground_pid_ = 0;
    std::string macro_status_, last_preview_;
    GamePreview game_preview_;
    std::wstring output_warning_;
    ULONGLONG output_warning_until_ = 0;
    std::wstring profile_;
    bool connected_ = false, observed_ = false;
    ULONGLONG started_ = 0, reconnect_ = 0;
    int checks_ = 0;
    ULONGLONG check_until_ = 0;
    std::uint32_t buttons_ = 0;
    bool dragging_ = false;
    bool output_paused_ = false;
    std::optional<PixelPoint> preview_;

    ID2D1Factory* d2d_factory_ = nullptr;
    IDWriteFactory* write_factory_ = nullptr;
    ID2D1DCRenderTarget* render_target_ = nullptr;
    ID2D1SolidColorBrush* panel_brush_ = nullptr;
    ID2D1SolidColorBrush* target_fill_brush_ = nullptr;
    ID2D1SolidColorBrush* target_stroke_brush_ = nullptr;
    ID2D1SolidColorBrush* selected_fill_brush_ = nullptr;
    ID2D1SolidColorBrush* selected_stroke_brush_ = nullptr;
    ID2D1SolidColorBrush* primary_text_brush_ = nullptr;
    ID2D1SolidColorBrush* secondary_text_brush_ = nullptr;
    IDWriteTextFormat* label_format_ = nullptr;
    IDWriteTextFormat* hint_format_ = nullptr;
};

HudWindow::HudWindow(std::unique_ptr<Impl> implementation) : implementation_(std::move(implementation)) {
}

HudWindow::~HudWindow() = default;

std::unique_ptr<HudWindow> HudWindow::Create(HINSTANCE instance, HudOptions options, std::wstring* error) {
    auto implementation = std::make_unique<Impl>(instance, std::move(options));
    if (!implementation->Initialize(error)) {
        implementation->RecordInitializationFailure(*error);
        return nullptr;
    }
    return std::unique_ptr<HudWindow>(new HudWindow(std::move(implementation)));
}

bool HudWindow::SetScene(HudScene scene, std::wstring* error) {
    return implementation_->SetScene(std::move(scene), error);
}

int HudWindow::Run() {
    return implementation_->Run();
}

} // namespace navshift
