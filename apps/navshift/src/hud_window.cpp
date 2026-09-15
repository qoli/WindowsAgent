#include "hud_window.h"

#include "controller_input.h"
#include "cursor_geometry.h"

#include <d2d1.h>
#include <dwrite.h>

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

template <typename T>
void Release(T*& value) {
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

}  // namespace

class HudWindow::Impl {
public:
    Impl(HINSTANCE instance, HudOptions options) : instance_(instance), options_(std::move(options)) {}

    ~Impl() {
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
        if (options_.log_file.empty()) {
            *error = L"--log-file is required for HUD acceptance evidence";
            return false;
        }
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

        const HRESULT d2d_result = D2D1CreateFactory(D2D1_FACTORY_TYPE_SINGLE_THREADED, &d2d_factory_);
        if (FAILED(d2d_result)) {
            *error = HResultText(L"D2D1CreateFactory", d2d_result);
            return false;
        }
        const HRESULT write_result = DWriteCreateFactory(
            DWRITE_FACTORY_TYPE_SHARED,
            __uuidof(IDWriteFactory),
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
        const DWORD extended_style = WS_EX_TOPMOST | WS_EX_LAYERED | WS_EX_TRANSPARENT | WS_EX_TOOLWINDOW | WS_EX_NOACTIVATE;
        hwnd_ = CreateWindowExW(
            extended_style,
            kWindowClass,
            L"Navshift HUD",
            WS_POPUP,
            monitor_rect_.left,
            monitor_rect_.top,
            width,
            height,
            nullptr,
            nullptr,
            instance_,
            this);
        if (hwnd_ == nullptr) {
            *error = L"CreateWindowExW failed: " + std::to_wstring(GetLastError());
            return false;
        }
        if (options_.demo) {
            controller_ = ControllerInput::Create(hwnd_, error);
            if (!controller_) {
                return false;
            }
            Log("controller_provider", "name", "directinput8-sony");
            Log("controller_provider", "product", NarrowAscii(controller_->ProductName()));
        }
        if (!options_.allow_capture && !SetWindowDisplayAffinity(hwnd_, kExcludeFromCapture)) {
            *error = L"SetWindowDisplayAffinity(WDA_EXCLUDEFROMCAPTURE) failed: " + std::to_wstring(GetLastError());
            return false;
        }
        if (!CreateBackBuffer(width, height, error) || !CreateGraphics(error)) {
            return false;
        }
        SetWindowPos(hwnd_, HWND_TOPMOST, monitor_rect_.left, monitor_rect_.top, width, height,
                     SWP_NOACTIVATE | SWP_SHOWWINDOW);
        Log("hud_started", "capture_visible", options_.allow_capture ? "true" : "false");
        Log("hud_started", "renderer", "direct2d-directwrite-layered-hwnd");
        if (options_.demo) {
            SetTimer(hwnd_, kControllerTimer, kControllerIntervalMs, nullptr);
        }
        if (options_.duration.has_value()) {
            SetTimer(hwnd_, kDurationTimer, static_cast<UINT>(options_.duration->count()), nullptr);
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
    static LRESULT CALLBACK WindowProc(HWND hwnd, UINT message, WPARAM wparam, LPARAM lparam) {
        Impl* self = reinterpret_cast<Impl*>(GetWindowLongPtrW(hwnd, GWLP_USERDATA));
        if (message == WM_NCCREATE) {
            const auto* create = reinterpret_cast<CREATESTRUCTW*>(lparam);
            self = static_cast<Impl*>(create->lpCreateParams);
            SetWindowLongPtrW(hwnd, GWLP_USERDATA, reinterpret_cast<LONG_PTR>(self));
        }
        switch (message) {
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
                    if (!self->UpdateController(&error)) {
                        self->Log("render_failed", "reason", NarrowAscii(error));
                        PostQuitMessage(1);
                    }
                } else if (self != nullptr && wparam == kDurationTimer) {
                    self->Log("duration_elapsed", "status", "closing");
                    DestroyWindow(hwnd);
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

    bool UpdateController(std::wstring* error) {
        ControllerState current;
        if (controller_ == nullptr || !controller_->Poll(&current, error)) {
            return false;
        }
        bool changed = false;
        if (!controller_state_observed_ || current.connected != previous_controller_.connected) {
            scene_->status = current.connected
                ? L"DUALSENSE / CONNECTED"
                : L"CONTROLLER DISCONNECTED";
            scene_->pointer_visible = current.connected;
            Log("controller_connection", "state", current.connected ? "connected" : "disconnected");
            controller_state_observed_ = true;
            changed = true;
        }
        if (!current.connected) {
            previous_controller_ = current;
            if (changed) {
                scene_->revision++;
                return Render(error);
            }
            return true;
        }

        const std::uint16_t pressed = static_cast<std::uint16_t>(current.buttons & ~previous_controller_.buttons);
        if ((pressed & controller_dpad_left) != 0) {
            if (!ApplyDirection(Direction::left, L"LEFT", &changed, error)) {
                return false;
            }
        } else if ((pressed & controller_dpad_right) != 0) {
            if (!ApplyDirection(Direction::right, L"RIGHT", &changed, error)) {
                return false;
            }
        } else if ((pressed & controller_dpad_up) != 0) {
            if (!ApplyDirection(Direction::up, L"UP", &changed, error)) {
                return false;
            }
        } else if ((pressed & controller_dpad_down) != 0) {
            if (!ApplyDirection(Direction::down, L"DOWN", &changed, error)) {
                return false;
            }
        }
        if ((pressed & controller_a) != 0) {
            if (!ClickMouse(MOUSEEVENTF_LEFTDOWN, MOUSEEVENTF_LEFTUP, error)) {
                return false;
            }
            scene_->status = L"A / SELECT / " + scene_->targets[scene_->selected_index].label;
            Log("controller_button", "button", "A");
            Log("mouse_click", "button", "left");
            changed = true;
        }
        if ((pressed & controller_b) != 0) {
            if (!ClickMouse(MOUSEEVENTF_RIGHTDOWN, MOUSEEVENTF_RIGHTUP, error)) {
                return false;
            }
            scene_->status = L"B / CONTEXT / " + scene_->targets[scene_->selected_index].label;
            Log("controller_button", "button", "B");
            Log("mouse_click", "button", "right");
            changed = true;
        }
        if ((pressed & controller_y) != 0) {
            scene_->status = L"Y / REFRESH HUD TARGETS";
            Log("controller_button", "button", "Y");
            changed = true;
        }

        const bool stick_active = current.right_x != 0.0F || current.right_y != 0.0F;
        if (stick_active) {
            constexpr double pixels_per_tick = 24.0;
            cursor_fraction_x_ += std::copysign(
                static_cast<double>(current.right_x * current.right_x), static_cast<double>(current.right_x)) * pixels_per_tick;
            cursor_fraction_y_ += std::copysign(
                static_cast<double>(current.right_y * current.right_y), static_cast<double>(current.right_y)) * pixels_per_tick;
            const long delta_x = static_cast<long>(std::trunc(cursor_fraction_x_));
            const long delta_y = static_cast<long>(std::trunc(cursor_fraction_y_));
            cursor_fraction_x_ -= static_cast<double>(delta_x);
            cursor_fraction_y_ -= static_cast<double>(delta_y);
            if ((delta_x != 0 || delta_y != 0) && !MoveRealCursor(delta_x, delta_y, error)) {
                return false;
            }
            scene_->status = L"RIGHT STICK / REAL CURSOR";
            changed = true;
        }
        if (stick_active != right_stick_active_) {
            Log("right_stick", "state", stick_active ? "active" : "idle");
            right_stick_active_ = stick_active;
        }
        previous_controller_ = current;
        if (changed) {
            scene_->revision++;
            return Render(error);
        }
        return true;
    }

    PixelRect MonitorPixels() const {
        return PixelRect{monitor_rect_.left, monitor_rect_.top, monitor_rect_.right, monitor_rect_.bottom};
    }

    bool ClickMouse(DWORD down_flag, DWORD up_flag, std::wstring* error) {
        std::array<INPUT, 2> inputs{};
        inputs[0].type = INPUT_MOUSE;
        inputs[0].mi.dwFlags = down_flag;
        inputs[1].type = INPUT_MOUSE;
        inputs[1].mi.dwFlags = up_flag;
        const UINT sent = SendInput(static_cast<UINT>(inputs.size()), inputs.data(), sizeof(INPUT));
        if (sent != static_cast<UINT>(inputs.size())) {
            *error = L"SendInput mouse click failed after " + std::to_wstring(sent) +
                     L" of 2 events: " + std::to_wstring(GetLastError());
            return false;
        }
        return true;
    }

    bool MoveRealCursor(long delta_x, long delta_y, std::wstring* error) {
        POINT current{};
        if (!GetCursorPos(&current)) {
            *error = L"GetCursorPos failed: " + std::to_wstring(GetLastError());
            return false;
        }
        const PixelPoint next = ClampToScreen(PixelPoint{current.x + delta_x, current.y + delta_y}, MonitorPixels());
        if (!SetCursorPos(next.x, next.y)) {
            *error = L"SetCursorPos for right-stick adjustment failed: " + std::to_wstring(GetLastError());
            return false;
        }
        scene_->pointer_x = NormalizeScreenX(next.x, MonitorPixels());
        scene_->pointer_y = NormalizeScreenY(next.y, MonitorPixels());
        scene_->pointer_visible = true;
        return true;
    }

    bool ApplyDirection(Direction direction, const wchar_t* name, bool* changed, std::wstring* error) {
        const std::size_t previous = scene_->selected_index;
        const std::size_t next = MoveSelection(*scene_, direction);
        scene_->selected_index = next;
        Log("controller_button", "button", "DPAD_" + NarrowAscii(name));
        if (next == previous) {
            scene_->status = L"D-PAD " + std::wstring(name) + L" / NO TARGET";
            Log("navigation_blocked", "direction", NarrowAscii(name));
        } else {
            const PixelPoint center = TargetCenter(scene_->targets[next].bounds, MonitorPixels());
            if (!SetCursorPos(center.x, center.y)) {
                *error = L"SetCursorPos for D-pad selection failed: " + std::to_wstring(GetLastError());
                return false;
            }
            cursor_fraction_x_ = 0.0;
            cursor_fraction_y_ = 0.0;
            scene_->pointer_x = NormalizeScreenX(center.x, MonitorPixels());
            scene_->pointer_y = NormalizeScreenY(center.y, MonitorPixels());
            scene_->pointer_visible = true;
            scene_->status = L"D-PAD " + std::wstring(name) + L" / " + scene_->targets[next].label;
            Log("selection_changed", "target", NarrowAscii(scene_->targets[next].id));
            Log("cursor_warped", "target", NarrowAscii(scene_->targets[next].id));
        }
        *changed = true;
        return true;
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
        monitor_rect_ = next;
        DiscardGraphics();
        DiscardBackBuffer();
        if (!CreateBackBuffer(width, height, error) || !CreateGraphics(error)) {
            return false;
        }
        SetWindowPos(hwnd_, HWND_TOPMOST, next.left, next.top, width, height, SWP_NOACTIVATE | SWP_SHOWWINDOW);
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
        result = write_factory_->CreateTextFormat(
            L"Segoe UI Variable Display", nullptr, DWRITE_FONT_WEIGHT_SEMI_BOLD,
            DWRITE_FONT_STYLE_NORMAL, DWRITE_FONT_STRETCH_NORMAL, 18.0F, L"en-us", &label_format_);
        if (FAILED(result)) {
            result = write_factory_->CreateTextFormat(
                L"Segoe UI", nullptr, DWRITE_FONT_WEIGHT_SEMI_BOLD,
                DWRITE_FONT_STYLE_NORMAL, DWRITE_FONT_STRETCH_NORMAL, 18.0F, L"en-us", &label_format_);
        }
        if (FAILED(result)) {
            *error = HResultText(L"CreateTextFormat(label)", result);
            return false;
        }
        result = write_factory_->CreateTextFormat(
            L"Segoe UI Variable Text", nullptr, DWRITE_FONT_WEIGHT_NORMAL,
            DWRITE_FONT_STYLE_NORMAL, DWRITE_FONT_STRETCH_NORMAL, 15.0F, L"en-us", &hint_format_);
        if (FAILED(result)) {
            result = write_factory_->CreateTextFormat(
                L"Segoe UI", nullptr, DWRITE_FONT_WEIGHT_NORMAL,
                DWRITE_FONT_STYLE_NORMAL, DWRITE_FONT_STRETCH_NORMAL, 15.0F, L"en-us", &hint_format_);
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

        const D2D1_ROUNDED_RECT status_panel{D2D1::RectF(24.0F, 24.0F, 390.0F, 88.0F), 16.0F, 16.0F};
        render_target_->FillRoundedRectangle(status_panel, panel_brush_);
        DrawText(scene_->title, D2D1::RectF(46.0F, 31.0F, 160.0F, 59.0F), label_format_, primary_text_brush_);
        DrawText(scene_->status, D2D1::RectF(46.0F, 56.0F, 368.0F, 82.0F), hint_format_, secondary_text_brush_);

        for (std::size_t index = 0; index < scene_->targets.size(); ++index) {
            const auto& target = scene_->targets[index];
            const auto& normalized = target.bounds;
            const D2D1_RECT_F box = D2D1::RectF(
                normalized.left * width,
                normalized.top * height,
                normalized.right * width,
                normalized.bottom * height);
            const bool selected = index == scene_->selected_index;
            const D2D1_ROUNDED_RECT rounded{box, 11.0F, 11.0F};
            render_target_->FillRoundedRectangle(rounded, selected ? selected_fill_brush_ : target_fill_brush_);
            render_target_->DrawRoundedRectangle(
                rounded, selected ? selected_stroke_brush_ : target_stroke_brush_, selected ? 4.0F : 2.0F);
            const float label_bottom = std::min(box.bottom, box.top + 42.0F);
            DrawText(target.label, D2D1::RectF(box.left + 12.0F, box.top, box.right - 12.0F, label_bottom),
                     label_format_, selected ? selected_stroke_brush_ : primary_text_brush_);
        }

        const float panel_width = std::min(680.0F, width - 48.0F);
        const float panel_left = (width - panel_width) * 0.5F;
        const D2D1_ROUNDED_RECT mapping_panel{
            D2D1::RectF(panel_left, height - 86.0F, panel_left + panel_width, height - 24.0F), 18.0F, 18.0F};
        render_target_->FillRoundedRectangle(mapping_panel, panel_brush_);
        DrawText(L"D-PAD   NAVIGATE        A   SELECT        B   CONTEXT        Y   REFRESH",
                 mapping_panel.rect, hint_format_, primary_text_brush_);

        if (scene_->pointer_visible) {
            const D2D1_POINT_2F pointer{scene_->pointer_x * width, scene_->pointer_y * height};
            render_target_->FillEllipse(D2D1::Ellipse(pointer, 9.0F, 9.0F), selected_stroke_brush_);
            render_target_->DrawEllipse(D2D1::Ellipse(pointer, 17.0F, 17.0F), primary_text_brush_, 3.0F);
        }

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
        Log("frame_presented", "revision", std::to_string(scene_->revision));
        return true;
    }

    void DrawText(const std::wstring& text, const D2D1_RECT_F& bounds, IDWriteTextFormat* format, ID2D1Brush* brush) {
        render_target_->DrawTextW(
            text.c_str(), static_cast<UINT32>(text.size()), format, bounds, brush,
            D2D1_DRAW_TEXT_OPTIONS_CLIP, DWRITE_MEASURING_MODE_NATURAL);
    }

    void Log(const std::string& event, const std::string& key, const std::string& value) {
        if (log_file_ == INVALID_HANDLE_VALUE) {
            return;
        }
        const auto now = std::chrono::system_clock::now();
        const auto milliseconds = std::chrono::duration_cast<std::chrono::milliseconds>(now.time_since_epoch()).count();
        std::ostringstream line;
        line << "{\"timestampUnixMs\":" << milliseconds << ",\"event\":\"" << event << "\",\""
             << key << "\":\"" << value << "\"}\r\n";
        const std::string bytes = line.str();
        DWORD written = 0;
        if (!WriteFile(log_file_, bytes.data(), static_cast<DWORD>(bytes.size()), &written, nullptr) || written != bytes.size()) {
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
    ControllerState previous_controller_;
    bool controller_state_observed_ = false;
    bool right_stick_active_ = false;
    double cursor_fraction_x_ = 0.0;
    double cursor_fraction_y_ = 0.0;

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

HudWindow::HudWindow(std::unique_ptr<Impl> implementation) : implementation_(std::move(implementation)) {}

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

}  // namespace navshift
