#include "hud_scene.h"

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
    std::cout << "hud_scene_tests passed\n";
    return 0;
}
