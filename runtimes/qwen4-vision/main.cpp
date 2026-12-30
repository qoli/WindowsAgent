#include "tower.h"
#include <mlx/version.h>

#include <array>
#include <bit>
#include <charconv>
#include <cmath>
#include <cstdio>
#include <stdexcept>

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
  if (std::printf("Q4V1 %d %d BF16 2048\n", size.width, size.height) < 0 ||
      std::fflush(stdout) != 0) {
    throw std::runtime_error("vision pipe closed");
  }

  // Use bulk stdio for the multi-megabyte records. On Apple libc++ the
  // standard iostreams can spend longer on a frame than the vision tower.
  // EOF is a normal shutdown only at a record boundary.
  std::vector<uint8_t> bgrx;
  for (;;) {
    std::array<int32_t, 3> header{};
    const size_t n = std::fread(header.data(), 1, sizeof(header), stdin);
    if (n == 0 && std::feof(stdin) && !std::ferror(stdin)) return 0;
    qwen4::Size src{header[1], header[2]};
    if (n != sizeof(header) || header[0] != 0x31563451 || !src.native()) {
      throw std::runtime_error("invalid Q4V1 frame");
    }
    bgrx.resize(size_t(src.width) * src.height * 4);
    if (std::fread(bgrx.data(), 1, bgrx.size(), stdin) != bgrx.size()) {
      throw std::runtime_error("truncated Q4V1 pixels");
    }
    auto out = tower.encode(qwen4::patches(bgrx, src, size));
    if (out.shape() != mx::Shape{size.tokens(), 2048}) throw std::runtime_error("bad output shape");
    const float* data = out.data<float>();
    for (size_t i = 0; i < out.size(); ++i) {
      if (!std::isfinite(data[i])) throw std::runtime_error("nonfinite vision feature");
    }
    const int32_t record[] = {0x31455653, size.tokens(), size.width / 32, size.height / 32, 2048};
    if (std::fwrite(record, 1, sizeof(record), stdout) != sizeof(record) ||
        std::fwrite(data, 1, out.nbytes(), stdout) != out.nbytes() ||
        std::fflush(stdout) != 0) {
      throw std::runtime_error("vision pipe closed");
    }
  }
}

}  // namespace

int main(int argc, char** argv) {
  try {
    if (argc < 4) throw std::invalid_argument("usage: qwen4-vision WIDTH HEIGHT SHARD...");
    return serve({number(argv[1]), number(argv[2])}, {argv + 3, size_t(argc - 3)});
  } catch (const std::exception& e) {
    std::fprintf(stderr, "qwen4-vision: %s\n", e.what());
    return 1;
  }
}
