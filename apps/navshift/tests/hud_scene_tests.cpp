#include "hud_scene.h"
#include "cursor_geometry.h"
#include "omniparser_ui_adapter.h"
#include "synthetic_ui_adapter.h"
#include "ui_snapshot.h"

#include <iostream>

int main() {
    std::wstring reason;
    auto scene = navshift::MakeDemoScene(99, 42);
    if (!navshift::IsValid(scene, &reason)) {
        std::wcerr << L"demo scene rejected: " << reason << L'\n';
        return 1;
    }
    if (scene.selected_index >= scene.targets.size() || scene.revision != 42) {
        std::cerr << "demo scene normalization failed\n";
        return 1;
    }
    auto invalid = scene;
    invalid.targets.front().bounds.right = 1.5F;
    if (navshift::IsValid(invalid, &reason)) {
        std::cerr << "invalid normalized rectangle was accepted\n";
        return 1;
    }
    invalid = scene;
    invalid.selected_index = invalid.targets.size();
    if (navshift::IsValid(invalid, &reason)) {
        std::cerr << "invalid selected index was accepted\n";
        return 1;
    }
    invalid = scene;
    invalid.pointer_x = -0.1F;
    if (navshift::IsValid(invalid, &reason)) {
        std::cerr << "invalid pointer coordinate was accepted\n";
        return 1;
    }
    auto navigation = navshift::MakeDemoScene(3, 1);
    if (navshift::MoveSelection(navigation, navshift::Direction::right) != 4 ||
        navshift::MoveSelection(navigation, navshift::Direction::down) != 5 ||
        navshift::MoveSelection(navigation, navshift::Direction::up) != 0) {
        std::cerr << "spatial navigation selected an unexpected target\n";
        return 1;
    }
    auto pointer = navshift::MakeDemoScene(0, 1);
    if (!navshift::MovePointer(&pointer, 0.0F, 0.2F) || pointer.pointer_y <= 0.5F) {
        std::cerr << "positive vertical axis did not move the HUD pointer down\n";
        return 1;
    }
    if (!navshift::MovePointer(&pointer, 0.0F, -0.4F) || pointer.pointer_y >= 0.5F) {
        std::cerr << "negative vertical axis did not move the HUD pointer up\n";
        return 1;
    }
    const navshift::PixelRect monitor{-1920, 0, 1920, 2160};
    const navshift::PixelPoint center = navshift::TargetCenter({0.25F, 0.25F, 0.75F, 0.75F}, monitor);
    if (center.x != 0 || center.y != 1080) {
        std::cerr << "target center did not map to physical monitor coordinates\n";
        return 1;
    }
    const navshift::PixelPoint clamped = navshift::ClampToScreen({5000, -100}, monitor);
    if (clamped.x != 1919 || clamped.y != 0) {
        std::cerr << "cursor point did not clamp to the monitor\n";
        return 1;
    }
    if (navshift::NormalizeScreenX(0, monitor) != 0.5F || navshift::NormalizeScreenY(1080, monitor) != 0.5F) {
        std::cerr << "physical cursor position did not normalize back to HUD coordinates\n";
        return 1;
    }
    navshift::SyntheticUiAdapter synthetic_adapter;
    navshift::UiSnapshot synthetic_snapshot;
    if (!synthetic_adapter.Capture(&synthetic_snapshot, &reason) ||
        !navshift::IsValid(synthetic_snapshot, &reason) ||
        navshift::BoxedElements(synthetic_snapshot).size() != 6) {
        std::wcerr << L"synthetic UI adapter failed: " << reason << L'\n';
        return 1;
    }
    const std::vector<navshift::OmniParserElement> parsed{
        {L"0", L"text", L"Heading", L"box_ocr_content_ocr", {0.1F, 0.1F, 0.4F, 0.2F}, false},
        {L"1", L"icon", L"", L"box_yolo_content_yolo", {0.5F, 0.5F, 0.6F, 0.6F}, true},
    };
    navshift::UiSnapshot omni_snapshot;
    if (!navshift::OmniParserUiAdapter::Adapt(L"capture-1", 3840, 2160, parsed, &omni_snapshot, &reason) ||
        omni_snapshot.provider != L"microsoft/OmniParser-v2.0" ||
        omni_snapshot.elements[1].label != L"Icon 1" ||
        navshift::BoxedElements(omni_snapshot).size() != 1) {
        std::wcerr << L"OmniParser UI adapter failed: " << reason << L'\n';
        return 1;
    }
    auto invalid_parsed = parsed;
    invalid_parsed[1].bbox_xyxy[2] = 1.5F;
    if (navshift::OmniParserUiAdapter::Adapt(L"capture-2", 3840, 2160, invalid_parsed, &omni_snapshot, &reason)) {
        std::cerr << "OmniParser UI adapter accepted an invalid bbox\n";
        return 1;
    }
    std::cout << "hud_scene_tests passed\n";
    return 0;
}
