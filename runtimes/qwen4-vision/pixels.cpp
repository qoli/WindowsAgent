#include "pixels.h"

#include <algorithm>
#include <cmath>
#include <numbers>
#include <stdexcept>

namespace qwen4 {

bool Size::native() const {
  return width > 0 && height > 0 && width <= 4096 * 2160 / height;
}

bool Size::model() const {
  return native() && width % 32 == 0 && height % 32 == 0 && tokens() <= 2048;
}

namespace {

// Match the separable RGB Lanczos-3 reference, including its rounding to
// an 8-bit channel between passes. Sample centers are half a pixel in.
constexpr int scale = 1 << 22;
struct Filter {
  int start;
  std::vector<int> weights;
};

double sinc(double x) {
  if (x == 0) return 1;
  x *= std::numbers::pi;
  return std::sin(x) / x;
}

std::vector<Filter> filters(int from, int to) {
  const double step = double(from) / to;
  const double radius = std::max(step, 1.0);
  std::vector<Filter> result;
  result.reserve(to);
  for (int j = 0; j < to; ++j) {
    const double center = (j + 0.5) * step;
    int start = std::max(0, int(center - 3 * radius + 0.5));
    int stop = std::min(from, int(center + 3 * radius + 0.5));
    std::vector<double> taps;
    double sum = 0;
    for (int k = start; k < stop; ++k) {
      const double x = (k + 0.5 - center) / radius;
      const double w = std::abs(x) < 3 ? sinc(x) * sinc(x / 3) : 0;
      sum += w;
      taps.push_back(w);
    }
    auto& filter = result.emplace_back(Filter{start, {}});
    for (double w : taps) filter.weights.push_back(int(std::round(scale * w / sum)));
  }
  return result;
}

uint8_t clip(int v) {
  return uint8_t(std::clamp(v >> 22, 0, 255));
}

}  // namespace

std::vector<float> patches(std::span<const uint8_t> pixels, Size src, Size dst) {
  if (!src.native() || !dst.model() ||
      pixels.size() != size_t(src.width) * src.height * 4 ||
      dst.width > 4096 * 2160 / src.height) {
    throw std::invalid_argument("invalid frame geometry");
  }
  const auto xs = filters(src.width, dst.width);
  const auto ys = filters(src.height, dst.height);
  const int stride = dst.width * 3;
  std::vector<uint8_t> rows(size_t(stride) * src.height);
  for (int y = 0; y < src.height; ++y) {
    const uint8_t* row = pixels.data() + 4 * (src.height - 1 - y) * src.width;
    auto* out = rows.data() + stride * y;
    for (const auto& f : xs) {
      const auto* p = row + f.start * 4;
      int r = scale / 2, g = r, b = r;
      for (int w : f.weights) {
        r += w * p[2];
        g += w * p[1];
        b += w * p[0];
        p += 4;
      }
      *out++ = clip(r);
      *out++ = clip(g);
      *out++ = clip(b);
    }
  }

  // [cell y,x][subpatch y,x][channel][time][pixel y,x].
  std::vector<float> out(size_t(dst.tokens()) * 4 * 1536);
  std::vector<int> sums(stride);
  for (int y = 0; y < dst.height; ++y) {
    std::fill(sums.begin(), sums.end(), scale / 2);
    const auto& f = ys[y];
    int offset = stride * f.start;
    for (int w : f.weights) {
      for (int i = 0; i < stride; ++i) sums[i] += w * rows[offset + i];
      offset += stride;
    }
    for (int x = 0; x < dst.width; ++x) {
      int cell = y / 32 * (dst.width / 32) + x / 32;
      int patch = cell * 4 + (y / 16 % 2) * 2 + x / 16 % 2;
      int index = patch * 1536 + y % 16 * 16 + x % 16;
      for (int c = 0; c < 3; ++c) {
        float v = clip(sums[x * 3 + c]) / 127.5f - 1.0f;
        out[index + c * 512] = out[index + c * 512 + 256] = v;
      }
    }
  }
  return out;
}

}  // namespace qwen4
