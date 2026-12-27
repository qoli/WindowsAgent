#include "virtual_pad.h"

#include <bcrypt.h>
#include <algorithm>
#include <array>
#include <bit>
#include <cstring>

namespace navshift {
namespace {
constexpr ULONG success = 0x20000000;

template <typename T> bool Resolve(HMODULE module, const char* name, T& target) {
    target = std::bit_cast<T>(GetProcAddress(module, name));
    return target != nullptr;
}

bool Verify(HANDLE file, const std::wstring& digest) {
    LARGE_INTEGER size{};
    if (!GetFileSizeEx(file, &size) || size.QuadPart < 1 || size.QuadPart > 32 * 1024 * 1024)
        return false;
    std::vector<UCHAR> bytes(static_cast<std::size_t>(size.QuadPart));
    DWORD length = 0;
    if (!ReadFile(file, bytes.data(), static_cast<DWORD>(bytes.size()), &length, nullptr) ||
        length != bytes.size())
        return false;
    std::array<UCHAR, 32> hash{};
    if (BCryptHash(BCRYPT_SHA256_ALG_HANDLE, nullptr, 0, bytes.data(), length, hash.data(),
                   static_cast<ULONG>(hash.size())) != 0)
        return false;
    constexpr wchar_t hex[] = L"0123456789abcdef";
    std::wstring actual;
    for (auto byte : hash) {
        actual += hex[byte >> 4];
        actual += hex[byte & 15];
    }
    return digest.size() == actual.size() && _wcsicmp(actual.c_str(), digest.c_str()) == 0;
}

XINPUT_GAMEPAD Report(PadOutput state) {
    static_assert(sizeof(XINPUT_GAMEPAD) == 12);
    return {static_cast<WORD>(state.buttons & 0xffff),
            static_cast<BYTE>((state.buttons & lt) ? 255 : state.left_trigger),
            static_cast<BYTE>((state.buttons & rt) ? 255 : state.right_trigger),
            static_cast<SHORT>(state.lx),
            static_cast<SHORT>(state.ly),
            static_cast<SHORT>(state.rx),
            static_cast<SHORT>(state.ry)};
}
} // namespace

bool VirtualPad::Open(const std::filesystem::path& library, const std::wstring& digest, int source_slot,
                      std::wstring* error) {
    auto fail = [&](const wchar_t* message) {
        *error = message;
        if (!Close())
            *error += L" / detach failed";
        return false;
    };
    if (attached_)
        return source_slot_ == source_slot || fail(L"Controller changed during Xbox output");
    if (digest.empty())
        return fail(L"Pad output needs --vigem-sha256");
    if (!library.is_absolute() || library.root_name().native().size() != 2)
        return fail(L"Local ViGEmClient.dll required");
    HANDLE file = CreateFileW(library.c_str(), GENERIC_READ, FILE_SHARE_READ, nullptr, OPEN_EXISTING,
                              FILE_ATTRIBUTE_NORMAL, nullptr);
    if (file == INVALID_HANDLE_VALUE)
        return fail(L"Cannot open ViGEmClient.dll");
    const bool verified = Verify(file, digest);
    if (verified)
        module_ = LoadLibraryExW(library.c_str(), nullptr, LOAD_LIBRARY_SEARCH_SYSTEM32);
    CloseHandle(file);
    if (!verified)
        return fail(L"ViGEmClient.dll SHA-256 mismatch");
    Allocate alloc = nullptr, alloc_target = nullptr;
    Connect connect = nullptr;
    Target add = nullptr;
    if (!module_ || !Resolve(module_, "vigem_alloc", alloc) || !Resolve(module_, "vigem_free", free_) ||
        !Resolve(module_, "vigem_connect", connect) || !Resolve(module_, "vigem_disconnect", disconnect_) ||
        !Resolve(module_, "vigem_target_x360_alloc", alloc_target) ||
        !Resolve(module_, "vigem_target_free", free_target_) || !Resolve(module_, "vigem_target_add", add) ||
        !Resolve(module_, "vigem_target_remove", remove_) ||
        !Resolve(module_, "vigem_target_x360_update", update_) ||
        !Resolve(module_, "vigem_target_x360_get_user_index", index_))
        return fail(L"Incompatible ViGEmClient.dll");
    client_ = alloc();
    if (!client_ || connect(client_) != success)
        return fail(L"Cannot connect to ViGEmBus");
    connected_ = true;
    target_ = alloc_target();
    if (!target_ || add(client_, target_) != success)
        return fail(L"Cannot attach Xbox 360 output");
    attached_ = true;
    if (update_(client_, target_, {}) != success)
        return fail(L"Cannot initialize pad");
    source_slot_ = source_slot;
    deadline_ = GetTickCount64() + 8000;
    return true;
}

bool VirtualPad::Poll(std::wstring* error) {
    if (slot_ >= 0)
        return true;
    auto fail = [&](const wchar_t* message) {
        *error = message;
        if (!Close())
            *error += L" / detach failed";
        return false;
    };
    if (!attached_)
        return fail(L"Xbox output is not attached");
    // Enumeration is asynchronous. Keep the controller unarmed and the HUD
    // responsive until we observe this target in its own neutral XInput slot.
    ULONG slot = 4;
    XINPUT_STATE state{};
    if (index_(client_, target_, &slot) != success || slot >= XUSER_MAX_COUNT ||
        read_(slot, &state) != ERROR_SUCCESS)
        return GetTickCount64() < deadline_ || fail(L"XInput output unavailable");
    if (static_cast<int>(slot) == source_slot_)
        return fail(L"Virtual pad selected as input");
    slot_ = static_cast<int>(slot);
    const XINPUT_GAMEPAD neutral{};
    const XINPUT_GAMEPAD startup{0, 0, 0, -3356, -1869, -3255, -848};
    if (std::memcmp(&state.Gamepad, &startup, sizeof(startup)) == 0) {
        XINPUT_GAMEPAD nudge{};
        nudge.sThumbLX = 1;
        if (update_(client_, target_, nudge) != success || update_(client_, target_, neutral) != success ||
            read_(slot, &state) != ERROR_SUCCESS)
            return fail(L"Cannot reset Xbox startup state");
    }
    if (std::memcmp(&state.Gamepad, &neutral, sizeof(neutral)) != 0)
        return fail(L"Xbox output is not neutral");
    return true;
}

bool VirtualPad::Apply(const PadOutput& state, std::wstring* error) {
    if (!dirty_ && last_ == state)
        return true;
    dirty_ = true;
    if (slot_ < 0 || update_(client_, target_, Report(state)) != success) {
        if (error)
            *error = L"Virtual pad update failed";
        return false;
    }
    dirty_ = false;
    last_ = state;
    return true;
}

bool VirtualPad::Close() {
    bool ok = true;
    if (attached_) {
        ok = update_(client_, target_, {}) == success;
        ok = remove_(client_, target_) == success && ok;
    }
    if (target_)
        free_target_(target_);
    if (connected_)
        disconnect_(client_);
    if (client_)
        free_(client_);
    if (module_)
        ok = FreeLibrary(module_) && ok;
    client_ = target_ = nullptr;
    module_ = nullptr;
    attached_ = connected_ = dirty_ = false;
    slot_ = -1;
    last_ = {};
    return ok;
}
} // namespace navshift
