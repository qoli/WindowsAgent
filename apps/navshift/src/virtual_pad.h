#pragma once

#include "game_mapping.h"

#include <windows.h>
#include <xinput.h>
#include <filesystem>

namespace navshift {

// Only a profile with explicit Pad outputs may request a target. Trust in the
// client DLL comes from the command line, never from an executable profile.
class VirtualPad {
  public:
    using Reader = decltype(&XInputGetState);
    explicit VirtualPad(Reader read = &XInputGetState) : read_(read) {}
    ~VirtualPad() { Close(); }
    VirtualPad(const VirtualPad&) = delete;
    VirtualPad& operator=(const VirtualPad&) = delete;

    bool Open(const std::filesystem::path& library, const std::wstring& digest, int source_slot,
              std::wstring* error);
    // Returns true while enumeration is pending. Slot() remains negative until neutral is verified.
    bool Poll(std::wstring* error);
    bool Apply(const PadOutput& state, std::wstring* error);
    bool Close();
    int Slot() const { return slot_; }

  private:
    Reader read_;
    HMODULE module_ = nullptr;
    void *client_ = nullptr, *target_ = nullptr;
    bool connected_ = false, attached_ = false;
    int slot_ = -1, source_slot_ = -1;
    ULONGLONG deadline_ = 0;
    PadOutput last_{};
    bool dirty_ = false;

    // ViGEmClient's public x64 ABI. XUSB_REPORT has the XINPUT_GAMEPAD layout.
    using Allocate = void* (*)();
    using Free = void (*)(void*);
    using Connect = ULONG (*)(void*);
    using Target = ULONG (*)(void*, void*);
    using Update = ULONG (*)(void*, void*, XINPUT_GAMEPAD);
    using Index = ULONG (*)(void*, void*, ULONG*);
    Free free_ = nullptr, disconnect_ = nullptr, free_target_ = nullptr;
    Target remove_ = nullptr;
    Update update_ = nullptr;
    Index index_ = nullptr;
};
} // namespace navshift
