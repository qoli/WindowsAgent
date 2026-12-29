#include "pixels.h"

#include <cmath>
#include <iostream>
#include <stdexcept>
#include <zlib.h>

using qwen4::Size;

// Frozen RGB-byte checksums from Pillow 13 LANCZOS and the original
// 2x2 spatial merge / two-sample temporal packing of a synthetic BGRX ramp.
void check(Size src, Size dst, unsigned long expected) {
  std::vector<uint8_t> pixels(src.width * src.height * 4);
  for (size_t i = 0; i < pixels.size(); ++i) pixels[i] = i * 17 + i / 7 * 73 + 5;
  auto p = qwen4::patches(pixels, src, dst);
  std::vector<uint8_t> bytes;
  bytes.reserve(p.size());
  for (float v : p) {
    if (!(v >= -1 && v <= 1)) throw std::runtime_error("patch out of range");
    bytes.push_back(uint8_t(std::round((v + 1) * 127.5)));
  }
  auto hash = crc32(0, bytes.data(), bytes.size());
  if (hash != expected) {
    std::cerr << src.width << "x" << src.height << " got " << std::hex << hash << "\n";
    throw std::runtime_error("patch order or resampling mismatch");
  }
}

int main() {
  check({83, 47}, {64, 32}, 0x00956faf);
  check({17, 29}, {32, 32}, 0x1e0efd00);
  check({2560, 1440}, {960, 544}, 0x81cd16aa);
  if (Size{64, 33}.model() || Size{2048, 2048}.model() ||
      Size{4097, 2160}.native() || Size{0, -1}.native()) return 1;
  try {
    qwen4::patches({}, {10, 20}, {32, 32});
    return 1;
  } catch (const std::invalid_argument&) {
    return 0;
  }
}
