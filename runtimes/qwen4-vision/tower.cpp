#include "tower.h"

#include <cmath>
#include <stdexcept>

namespace qwen4 {
namespace mx = mlx::core;
using mx::array;
using mx::Shape;

namespace {

// Match the fused MLX activation and rotary expressions. Only the forward
// pass is needed. All arguments are explicit so no screen can be captured
// as a graph constant.
array rotate(const array& t, const array& cosine, const array& sine) {
  static auto fn = mx::compile([](const std::vector<array>& a) {
    auto halves = mx::split(a[0], 2, 3);
    auto rotated = mx::concatenate({-halves[1], halves[0]}, 3);
    return std::vector<array>{mx::astype(a[0] * a[1] + rotated * a[2], a[0].dtype())};
  });
  return fn({t, cosine, sine}).front();
}

array gelu_tanh(const array& x) {
  static auto fn = mx::compile([](const std::vector<array>& a) {
    const auto c = [&](float f) { return array(f, a[0].dtype()); };
    auto z = mx::clip(a[0], c(-10), c(10));
    auto u = c(1) + mx::tanh(c(0.7978845608f) * (z + c(0.044715f) * mx::power(z, c(3))));
    return std::vector<array>{c(0.5f) * a[0] * u};
  }, true);
  return fn({x}).front();
}

array gelu(const array& x) {
  static auto fn = mx::compile([](const std::vector<array>& a) {
    const auto& z = a[0];
    return std::vector<array>{
        z * (array(1, z.dtype()) + mx::erf(z / array(std::sqrt(2.0f), z.dtype()))) /
        array(2, z.dtype())};
  }, true);
  return fn({x}).front();
}

}  // namespace

Tower::Tower(Size size, std::span<char*> shards) : size_(size) {
  if (!size.model()) throw std::invalid_argument("invalid model size");
  for (const char* path : shards) {
    // MLX loads lazily. Retain only the visual tensors from mixed shards.
    auto [arrays, metadata] = mx::load_safetensors(path);
    for (const auto& [name, tensor] : arrays) {
      constexpr std::string_view prefix = "vision_tower.";
      if (name.starts_with(prefix) &&
          !weights_.emplace(name.substr(prefix.size()), tensor).second) {
        throw std::runtime_error("duplicate vision tensor");
      }
    }
  }
  std::vector<array> params;
  auto check = [&](const std::string& name, const Shape& shape) {
    const auto& a = weights_.at(name);
    if (a.shape() != shape || a.dtype() != mx::bfloat16) {
      throw std::runtime_error("expected Qwen4 BF16 vision layout at " + name);
    }
    params.push_back(a);
  };
  auto layer = [&](const std::string& name, Shape shape) {
    check(name + ".weight", shape);
    check(name + ".bias", {shape[0]});
  };
  layer("patch_embed.proj", {1152, 2, 16, 16, 3});
  check("pos_embed.weight", {2304, 1152});
  for (int i = 0; i < 27; ++i) {
    auto block = "blocks." + std::to_string(i) + ".";
    layer(block + "norm1", {1152});
    layer(block + "norm2", {1152});
    layer(block + "attn.qkv", {3456, 1152});
    layer(block + "attn.proj", {1152, 1152});
    layer(block + "mlp.linear_fc1", {4304, 1152});
    layer(block + "mlp.linear_fc2", {1152, 4304});
  }
  layer("merger.norm", {1152});
  layer("merger.linear_fc1", {4608, 4608});
  layer("merger.linear_fc2", {2048, 4608});
  if (weights_.size() != params.size()) throw std::runtime_error("extra vision tensors");
  mx::eval(params);
  auto& proj = weights_.at("patch_embed.proj.weight");
  proj = mx::contiguous(mx::reshape(mx::moveaxis(proj, 4, 1), {1152, 1536}));
  prepare_positions();
  mx::eval(proj);
}

void Tower::prepare_positions() {
  // Each group of four patch positions becomes a single language token.
  // The learned grid is 48x48. Interpolate in the same block order as RoPE.
  const int h = size_.height / 16, w = size_.width / 16, n = w * h;
  std::vector<int> rows, cols;
  for (int y = 0; y < h; y += 2) {
    for (int x = 0; x < w; x += 2) {
      for (int k = 0; k < 4; ++k) {
        rows.push_back(y + k / 2);
        cols.push_back(x + k % 2);
      }
    }
  }
  const auto row = array(rows.begin(), {n});
  const auto col = array(cols.begin(), {n});
  auto y = mx::take(mx::linspace(0, 47, h), row, 0);
  auto x = mx::take(mx::linspace(0, 47, w), col, 0);
  auto y0 = mx::astype(y, mx::int32);
  auto x0 = mx::astype(x, mx::int32);
  auto y1 = mx::minimum(y0 + 1, array(47));
  auto x1 = mx::minimum(x0 + 1, array(47));
  auto dy = y - mx::astype(y0, mx::float32);
  auto dx = x - mx::astype(x0, mx::float32);
  const auto& table = weights_.at("pos_embed.weight");
  auto part = [&](const array& r, const array& c, const array& weight) {
    return mx::take(table, r * 48 + c, 0) *
           mx::reshape(mx::astype(weight, table.dtype()), {n, 1});
  };
  position_.push_back(part(y0, x0, (1 - dy) * (1 - dx)) +
                      part(y0, x1, (1 - dy) * dx) +
                      part(y1, x0, dy * (1 - dx)) + part(y1, x1, dy * dx));
  const auto inv = 1.0f / mx::power(array(10000.0f), mx::arange(0, 36, 2, mx::float32) / 36.0f);
  const auto freq = mx::outer(mx::arange(std::max(h, w), mx::float32), inv);
  auto half = mx::concatenate({mx::take(freq, row, 0), mx::take(freq, col, 0)}, 1);
  auto theta = mx::reshape(mx::concatenate({half, half}, 1), {1, n, 1, 72});
  position_.push_back(mx::cos(theta));
  position_.push_back(mx::sin(theta));
  mx::eval(position_);
}

array Tower::linear(const array& x, const std::string& prefix) const {
  return mx::addmm(weights_.at(prefix + ".bias"), x,
                   mx::transpose(weights_.at(prefix + ".weight")));
}

array Tower::norm(const array& x, const std::string& prefix) const {
  return mx::fast::layer_norm(x, weights_.at(prefix + ".weight"),
                              weights_.at(prefix + ".bias"), 1e-6f);
}

array Tower::attention(const array& x, const std::string& prefix) const {
  const int n = x.shape(0);
  auto qkv = mx::reshape(linear(x, prefix + ".qkv"), {n, 3, 16, 72});
  auto pieces = mx::split(mx::transpose(qkv, {1, 0, 2, 3}), 3, 0);
  auto heads = [&](const array& t, bool rotary) {
    auto v = rotary ? rotate(t, position_[1], position_[2]) : t;
    // Use MLX's 80-wide fused attention with the *original* 72-wide scale.
    return mx::pad(mx::transpose(v, {0, 2, 1, 3}), {3}, {0}, {8}, array(0, t.dtype()));
  };
  auto attn = mx::fast::scaled_dot_product_attention(
      heads(pieces[0], true), heads(pieces[1], true), heads(pieces[2], false),
      1.0f / std::sqrt(72.0f));
  auto unpadded = mx::slice(attn, {0, 0, 0, 0}, {1, 16, n, 72});
  auto result = mx::reshape(mx::transpose(unpadded, {0, 2, 1, 3}), {n, 1152});
  return linear(result, prefix + ".proj");
}

array Tower::encode(std::span<const float> patches) const {
  const int n = size_.tokens() * 4;
  if (patches.size() != size_t(n) * 1536) throw std::invalid_argument("invalid patch count");
  auto pixels = mx::astype(array(patches.begin(), {n, 1536}), mx::bfloat16);
  auto x = mx::matmul(pixels, mx::transpose(weights_.at("patch_embed.proj.weight"))) +
           weights_.at("patch_embed.proj.bias") + position_[0];
  for (int i = 0; i < 27; ++i) {
    const auto p = "blocks." + std::to_string(i) + ".";
    x = x + attention(norm(x, p + "norm1"), p + "attn");
    auto t = linear(norm(x, p + "norm2"), p + "mlp.linear_fc1");
    x = x + linear(gelu_tanh(t), p + "mlp.linear_fc2");
  }
  auto merged = mx::reshape(norm(x, "merger.norm"), {n / 4, 4608});
  auto z = linear(merged, "merger.linear_fc1");
  auto result = mx::contiguous(mx::astype(linear(gelu(z), "merger.linear_fc2"), mx::float32));
  mx::eval(result);
  return result;
}

}  // namespace qwen4
