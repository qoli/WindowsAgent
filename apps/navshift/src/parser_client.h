#pragma once

#include "screen_parser.h"
#include <windows.h>
#include <filesystem>

namespace navshift {

std::filesystem::path AppDirectory();

class ParserClient {
  public:
    ParserClient() = default;
    ParserClient(const ParserClient&) = delete;
    ParserClient& operator=(const ParserClient&) = delete;
    ~ParserClient();
    bool Start(int width, int height, std::wstring* error);
    bool Poll(UiSnapshot* snapshot, std::wstring* error);
    bool Busy() const { return pending_; }
    void Stop();

  private:
    bool Launch();
    HANDLE process_ = nullptr, input_ = nullptr, output_ = nullptr;
    ULONGLONG sequence_ = 0, started_ = 0;
    int width_ = 0, height_ = 0;
    bool pending_ = false;
    std::string buffer_;
};
} // namespace navshift
