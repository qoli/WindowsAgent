# Native RGB24, 848 x 76, top left (1692, 1064).
CENTERS = [39, 109, 179, 250, 320, 390, 460, 530, 601, 671, 741, 811]

def rail(pixels, x):
    red = 0
    blue = 0
    for dx in range(-25, 25):
        p = pixels[74 * 848 + x + dx]
        red += p // 65536
        blue += p % 256
    return red > 55 * 50 and red < 125 * 50 and red - blue > 10 * 50

def between(value, low, high):
    return low <= value and value <= high

def classify(pixels, x):
    # Interior texture, background and icon colour counts over 400 samples.
    dark, mid, lit, bright, white, warm, cool, green, blue = [0] * 9
    for y in range(9, 69, 3):
        for dx in range(-30, 30, 3):
            p = pixels[y * 848 + x + dx]
            r, g, b = p // 65536, (p // 256) % 256, p % 256
            total = r + g + b
            if total < 20:
                dark += 1
            if total > 50:
                mid += 1
            if total > 160:
                lit += 1
            if total > 310:
                bright += 1
            if r > 170 and g > 156 and b > 120:
                white += 1
            if r > b + 50:
                warm += 1
            if b > r + 90:
                cool += 1
            if r < 50 and g - r > 30 and g - b > 25:
                green += 1
            if r < 50 and b - r > 35 and b - g > 24:
                blue += 1

    if lit <= 2 and between(dark, 15, 70) and between(mid, 190, 310) and green + blue <= 2:
        return "EMPTY", False
    if green >= 20 or (green <= 3 and blue >= 20):
        if between(bright, 160, 245) and between(white, 65, 125) and between(warm, 20, 80) and cool <= 10:
            return "GEM", green >= 20
        if between(bright, 100, 170) and between(white, 12, 60) and warm <= 5 and between(cool, 80, 150):
            return "SHARD", green >= 20
        if between(bright, 60, 120) and between(white, 12, 60) and between(warm, 70, 135) and cool <= 5:
            return "SCROLL", green >= 20
    return "UNKNOWN", False

def main(ctx):
    s = observer.screen.read_region(x=1269, y=798, w=636, h=57, sampling="native")
    f, im, region = s["frame"], s["image"], s["physicalRegion"]
    fg = f["foreground"]
    if fg["executableName"].lower() != "pathofexilesteam.exe" or f["width"] != 2560 or f["height"] != 1440:
        return job.fail(code="INVENTORY_PROFILE", message="expected Steam foreground and 2560x1440")
    if s["sampling"] != "native" or region["left"] != 1692 or region["top"] != 1064 or region["width"] != 848 or region["height"] != 76:
        return job.fail(code="INVENTORY_REGION", message="unexpected native strip")
    if im["encoding"] != "rgb24-packed" or im["width"] != 848 or im["height"] != 76 or len(im["pixels"]) != 64448:
        return job.fail(code="INVENTORY_PIXELS", message="malformed RGB24 strip")
    cells = []
    highlight = 0
    for x in CENTERS:
        if not rail(im["pixels"], x):
            cells = ["UNKNOWN"] * 12
            highlight = 0
            break
        item, green = classify(im["pixels"], x)
        cells.append(item)
        if green:
            if highlight:
                cells = ["UNKNOWN"] * 12
                highlight = 0
                break
            highlight = len(cells)
    return {"schemaVersion": 1, "source": "resident-wgc", "capturedAt": f["capturedAt"],
            "processId": fg["processId"], "cells": cells, "highlight": highlight}
