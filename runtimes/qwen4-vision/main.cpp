#include "tower.h"
#include <mlx/version.h>

#include <array>
#include <bit>
#include <charconv>
#include <cmath>
#include <iostream>

namespace {

int number(const char* value) {
  const auto end = value + std::char_traits<char>::length(value);
  int n = 0;
  auto parsed = std::from_chars(value, end, n);
  if (parsed.ec != std::errc{} || parsed.ptr != end) throw std::invalid_argument("invalid integer");
  return n;
}

int serve(qwen4::Size size, std::span<char*> shards) {
  namespace mx = mlx::core;
  static_assert(std::endian::native == std::endian::little);
  if (std::string_view(mx::version()) != "0.33.0") {
    throw std::runtime_error("requires the MLX 0.33.0 dynamic library");
  }
  if (!mx::metal::is_available() || mx::default_device() != mx::Device::gpu ||
      std::get<std::string>(mx::device_info().at("device_name")) != "Apple M2 Ultra") {
    throw std::runtime_error("requires Apple M2 Ultra with MLX Metal");
  }
  mx::set_cache_limit(256u << 20);
  qwen4::Tower tower(size, shards);
  std::cout << "Q4V1 " << size.width << ' ' << size.height << " BF16 2048\n" << std::flush;

  // The parent owns both pipes. A partially received frame is terminal.
  while (std::cin.peek() != EOF) {
    std::array<int32_t, 3> header{};
    std::cin.read(reinterpret_cast<char*>(header.data()), sizeof(header));
    qwen4::Size src{header[1], header[2]};
    if (!std::cin || header[0] != 0x31563451 || !src.native()) {
      throw std::runtime_error("invalid Q4V1 frame");
    }
    std::vector<uint8_t> bgrx(size_t(src.width) * src.height * 4);
    std::cin.read(reinterpret_cast<char*>(bgrx.data()), bgrx.size());
    if (!std::cin) throw std::runtime_error("truncated Q4V1 pixels");
    auto out = tower.encode(qwen4::patches(bgrx, src, size));
    if (out.shape() != mx::Shape{size.tokens(), 2048}) throw std::runtime_error("bad output shape");
    const float* data = out.data<float>();
    for (size_t i = 0; i < out.size(); ++i) {
      if (!std::isfinite(data[i])) throw std::runtime_error("nonfinite vision feature");
    }
    const int32_t record[] = {0x31455653, size.tokens(), size.width / 32, size.height / 32, 2048};
    std::cout.write(reinterpret_cast<const char*>(record), sizeof(record));
    std::cout.write(reinterpret_cast<const char*>(data), out.nbytes()).flush();
    if (!std::cout) throw std::runtime_error("vision pipe closed");
  }
  return std::cin.bad() ? 1 : 0;
}

}  // namespace

int main(int argc, char** argv) {
  std::ios::sync_with_stdio(false);
  std::cin.tie(nullptr);
  try {
    if (argc < 4) throw std::invalid_argument("usage: qwen4-vision WIDTH HEIGHT SHARD...");
    return serve({number(argv[1]), number(argv[2])}, {argv + 3, size_t(argc - 3)});
  } catch (const std::exception& e) {
    std::cerr << "qwen4-vision: " << e.what() << '\n';
    return 1;
  }
}
