#pragma once

#include "ui_snapshot.h"

namespace navshift {

class SyntheticUiAdapter final : public UiAdapter {
public:
    bool Capture(UiSnapshot* snapshot, std::wstring* error) override;
};

}  // namespace navshift
