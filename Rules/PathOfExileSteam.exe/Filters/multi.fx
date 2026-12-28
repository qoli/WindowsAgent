// Detect light text, warm titles and saturated value labels on dark UI.
int score(int3 c) {
    int white = min(c.r, min(c.g, c.b));
    int gold = min(c.r, c.g + 24) - max(0, c.b - 150);
    int cool = min(c.b, min(c.r + 68, c.g + 68)) - max(0, c.r - c.b);
    int warm = c.r - max(0, max(c.g, c.b) - 110);
    int value = max(max(white, gold), max(cool, warm));
    return (value - p.low) * p.gain;
}
