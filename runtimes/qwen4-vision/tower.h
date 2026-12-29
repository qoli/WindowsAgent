#pragma once
#include "pixels.h"

#include <mlx/mlx.h>
#include <string>
#include <unordered_map>

namespace qwen4 {

// One image, no padding, no deepstack. Geometry and the validated BF16
// parameters are resident. Every invocation rebuilds all image features.
class Tower {
 public:
  Tower(Size size, std::span<char*> shards);
  mlx::core::array encode(std::span<const float> patches) const;

 private:
  using Tensor = mlx::core::array;
  Size size_;
  std::unordered_map<std::string, Tensor> weights_;
  std::vector<Tensor> position_;
  Tensor linear(const Tensor& x, const std::string& prefix) const;
  Tensor norm(const Tensor& x, const std::string& prefix) const;
  Tensor attention(const Tensor& x, const std::string& prefix) const;
  void prepare_positions();
};

}  // namespace qwen4
