// Estimate contrast separately for each rectified line. Limit gain to 2x.
int3 filter(int3 c) {
    int lo = percentile(2);
    int delta = max(1, percentile(98) - lo);
    int r = max(0, c.r - lo);
    int g = max(0, c.g - lo);
    int b = max(0, c.b - lo);
    return int3(min(2 * r, r * 255 / delta),
                min(2 * g, g * 255 / delta),
                min(2 * b, b * 255 / delta));
}
