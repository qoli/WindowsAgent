#pragma once

#include <cstdint>

namespace navshift {

// Low 16 bits follow the XInput wire layout. Triggers use two extra bits.
enum ControllerButton : std::uint32_t {
    controller_dpad_up = 1,
    controller_dpad_down = 2,
    controller_dpad_left = 4,
    controller_dpad_right = 8,
    menu = 16,
    view = 32,
    ls = 64,
    rs = 128,
    lb = 256,
    rb = 512,
    controller_a = 4096,
    controller_b = 8192,
    controller_x = 16384,
    controller_y = 32768,
    lt = 65536,
    rt = 131072
};

struct ControllerState {
    bool connected = false;
    std::uint32_t buttons = 0;
    float right_x = 0, right_y = 0, left_x = 0, left_y = 0;
    std::uint8_t left_trigger = 0, right_trigger = 0; // XInput pressure, absent on digital sources
};

std::uint32_t DecodeHid(const unsigned char* buttons, bool ultimate);
float NormalizeAxis(long value, int deadzone);
ControllerState DecodeXbox(std::uint16_t buttons, unsigned char left, unsigned char right, short lx, short ly,
                           short rx, short ry);

} // namespace navshift
