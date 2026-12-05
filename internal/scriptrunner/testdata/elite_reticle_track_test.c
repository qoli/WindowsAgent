#include <assert.h>

#include "reticle.c"

static uint32_t pixels[height * width];
static const uint32_t orange = UINT32_C(0xffa020);

static void draw_label_line(int x, int y)
{
    for (int start = x; start < x + 90; start += 13)
        for (int row = y; row < y + 9; row++)
            for (int column = start; column < start + 5; column++)
                pixels[row * width + column] = orange;
}

static void test_label(int stacked)
{
    const int x = 88, y = 88, radius = 44;
    const int left = 800, top = 350;
    int32_t geometry[8] = {left, top, x, y, left + x + 34,
        top + y - (stacked ? 39 : 19), left + x + 126, top + y - 9};
    memset(pixels, 0, sizeof(pixels));
    for (int dy = -radius - 1; dy <= radius + 1; dy++) {
        for (int dx = -radius - 1; dx <= radius + 1; dx++) {
            int distance = square(dx) + square(dy);
            if ((dx <= 0 || dy >= 0) && distance >= square(radius - 1) && distance <= square(radius + 1))
                pixels[(y + dy) * width + x + dx] = orange;
        }
    }
    for (int column = x + radius; column < x + 96; column++)
        pixels[y * width + column] = orange;
    if (stacked)
        draw_label_line(x + 34, y - 38);
    draw_label_line(x + 34, y - 18);

    int32_t empty_label[label_words] = {0};
    int32_t empty_flow[flow_words] = {0};
    ReticleResult seed, result;
    assert(elite_reticle_track(pixels, geometry, empty_label, empty_flow, &seed) == 0);
    assert(seed.status == seeded);
    assert(elite_reticle_track(pixels, geometry, seed.label, seed.flow, &result) == 0);
    assert(result.status == tracked && result.leader_connected == 1);
    assert(abs(result.x - left - x) <= 1 && abs(result.y - top - y) <= 1);

    memset(&pixels[y * width + x + 54], 0, 10 * sizeof(pixels[0]));
    assert(elite_reticle_track(pixels, geometry, seed.label, seed.flow, &result) == 0);
    assert(result.status == leader_disconnected && result.leader_connected == 0);
}

int main(void)
{
    test_label(0);
    test_label(1);
    return 0;
}
