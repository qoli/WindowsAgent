#pragma once

#include "ui_snapshot.h"

namespace navshift {

// A complete reply is validated before any targets become visible.
bool DecodeScan(const std::string& reply, unsigned long long sequence, int width, int height, UiSnapshot* result,
                std::wstring* error);

} // namespace navshift
