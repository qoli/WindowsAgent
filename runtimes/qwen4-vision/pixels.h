#pragma once

#include <cstdint>
#include <span>
#include <vector>

namespace qwen4 {

struct Size {
  int width;
  int height;
  bool native() const;
  bool model() const;
  int tokens() const { return (width / 32) * (height / 32); }
};

// Packed BGRX, native bottom row first, no row padding. The model consumes
// RGB in merge-cell order, four spatial patches per cell, two time samples.
std::vector<float> patches(std::span<const uint8_t> pixels, Size src, Size dst);

}  // namespace qwen4
