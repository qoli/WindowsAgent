#include "hud_scene.h"

#include "synthetic_ui_adapter.h"
#include "ui_snapshot.h"

#include <algorithm>
#include <array>
#include <cmath>
#include <limits>

#include <cmath>

namespace navshift {

bool IsValid(const HudScene& scene, std::wstring* reason) {
    const auto fail = [reason](const wchar_t* message) {
        if (reason != nullptr) {
            *reason = message;
        }
        return false;
    };
    if (scene.title.empty()) {
        return fail(L"HUD scene title is required");
    }
    if (scene.selected_index >= std::max<std::size_t>(1,scene.targets.size())) {
        return fail(L"HUD selected index is outside the target collection");
    }
    if (!std::isfinite(scene.pointer_x + scene.pointer_y) || scene.pointer_x < 0.0F || scene.pointer_x > 1.0F || scene.pointer_y < 0.0F || scene.pointer_y > 1.0F) {
        return fail(L"HUD pointer position must use normalized coordinates");
    }
    for (const auto& target : scene.targets) {
        if (target.id.empty() || target.label.empty()) {
            return fail(L"HUD target id and label are required");
        }
        const auto& box = target.bounds;
        if (!std::isfinite(box.left + box.top + box.right + box.bottom) || box.left < 0.0F || box.top < 0.0F || box.right > 1.0F || box.bottom > 1.0F ||
            box.left >= box.right || box.top >= box.bottom) {
            return fail(L"HUD target bounds must be a non-empty normalized rectangle");
        }
    }
    return true;
}

HudScene MakeDemoScene(std::size_t selected_index, unsigned long long revision) {
    SyntheticUiAdapter adapter;
    UiSnapshot snapshot;
    std::wstring error;
    if (!adapter.Capture(&snapshot, &error)) {
        return {};
    }
    std::vector<HudTarget> targets;
    for (const auto& element : BoxedElements(snapshot)) {
        targets.push_back(HudTarget{element.id, element.label, element.bounds});
    }
    selected_index %= targets.size();
    return HudScene{L"NAVSHIFT", L"CONNECTING CONTROLLER", std::move(targets), selected_index, 0.5F, 0.5F, false, revision};
}

std::size_t MoveSelection(const HudScene& scene, Direction direction, float aspect) {
    if (scene.targets.empty() || scene.selected_index >= scene.targets.size()) {
        return scene.selected_index;
    }
    const auto center = [](const NormalizedRect& bounds) {
        return std::array<float, 2>{(bounds.left + bounds.right) * 0.5F, (bounds.top + bounds.bottom) * 0.5F};
    };
    const auto origin = scene.anchored ? center(scene.targets[scene.selected_index].bounds)
                                       : std::array<float,2>{scene.pointer_x,scene.pointer_y};
    std::size_t best_index = scene.selected_index;
    float best_score = std::numeric_limits<float>::infinity();
    for (std::size_t index = 0; index < scene.targets.size(); ++index) {
        if (scene.anchored && index == scene.selected_index) {
            continue;
        }
        const auto candidate = center(scene.targets[index].bounds);
        const float dx = (candidate[0] - origin[0])*aspect;
        const float dy = candidate[1] - origin[1];
        float forward = 0.0F;
        float perpendicular = 0.0F;
        bool eligible = false;
        switch (direction) {
            case Direction::left:
                eligible = dx < 0.0F;
                forward = -dx;
                perpendicular = std::abs(dy);
                break;
            case Direction::right:
                eligible = dx > 0.0F;
                forward = dx;
                perpendicular = std::abs(dy);
                break;
            case Direction::up:
                eligible = dy < 0.0F;
                forward = -dy;
                perpendicular = std::abs(dx);
                break;
            case Direction::down:
                eligible = dy > 0.0F;
                forward = dy;
                perpendicular = std::abs(dx);
                break;
        }
        if (!eligible) {
            continue;
        }
        const float score = forward + perpendicular * 2.5F;
        if (score < best_score) {
            best_score = score;
            best_index = index;
        }
    }
    return best_index;
}

bool MovePointer(HudScene* scene, float delta_x, float delta_y) {
    if (scene == nullptr) {
        return false;
    }
    const float previous_x = scene->pointer_x;
    const float previous_y = scene->pointer_y;
    scene->pointer_x = std::clamp(scene->pointer_x + delta_x, 0.0F, 1.0F);
    scene->pointer_y = std::clamp(scene->pointer_y + delta_y, 0.0F, 1.0F);
    return scene->pointer_x != previous_x || scene->pointer_y != previous_y;
}

}  // namespace navshift
