#include "synthetic_ui_adapter.h"

namespace navshift {

bool SyntheticUiAdapter::Capture(UiSnapshot* snapshot, std::wstring* error) {
    if (snapshot == nullptr) {
        *error = L"synthetic UI adapter requires an output snapshot";
        return false;
    }
    *snapshot = UiSnapshot{
        L"synthetic",
        L"synthetic-browser-layout-v1",
        1920,
        1080,
        {
            {L"address", L"Address bar", L"synthetic", {0.17F, 0.10F, 0.76F, 0.16F}, true},
            {L"back", L"Back", L"synthetic", {0.045F, 0.10F, 0.085F, 0.16F}, true},
            {L"new-tab", L"New tab", L"synthetic", {0.78F, 0.10F, 0.90F, 0.16F}, true},
            {L"primary-card", L"Primary action", L"synthetic", {0.18F, 0.33F, 0.43F, 0.55F}, true},
            {L"secondary-card", L"Secondary action", L"synthetic", {0.56F, 0.33F, 0.81F, 0.55F}, true},
            {L"continue", L"Continue", L"synthetic", {0.39F, 0.68F, 0.61F, 0.76F}, true},
        },
    };
    return true;
}

}  // namespace navshift
