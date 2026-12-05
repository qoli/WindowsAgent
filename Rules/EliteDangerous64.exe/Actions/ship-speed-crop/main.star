WIDTH = 59
HEIGHT = 53
CALIBRATED_TOP = 14
NUMBER_HEIGHT = 39
TOP_MARGIN = 3

def is_glyph_color(pixel):
    red = pixel // 65536
    green = pixel // 256 % 256
    blue = pixel % 256
    return red >= 177 and green >= 50 and blue <= 150 and red - blue >= 65 and green - blue >= 20

def component_is_digit(seed, pixels, visited):
    queue = [seed]
    visited[seed] = True
    left, right = seed % WIDTH, seed % WIDTH
    top, bottom = seed // WIDTH, seed // WIDTH
    for cursor in range(WIDTH * HEIGHT):
        if cursor == len(queue):
            break
        index = queue[cursor]
        x, y = index % WIDTH, index // WIDTH
        left, right = min(left, x), max(right, x)
        top, bottom = min(top, y), max(bottom, y)
        for ny in range(max(2, y - 1), min(50, y + 2)):
            for nx in range(max(0, x - 1), min(57, x + 2)):
                neighbor = ny * WIDTH + nx
                if not visited[neighbor] and is_glyph_color(pixels[neighbor]):
                    visited[neighbor] = True
                    queue.append(neighbor)
    width, height = right - left + 1, bottom - top + 1
    return left >= 5 and width >= 3 and width <= 18 and height >= 10 and height <= 23 and len(queue) >= 22

def main(ctx):
    pixels = ctx.inputs["image"]["pixels"]
    visited = [False] * (WIDTH * HEIGHT)
    for y in range(2, CALIBRATED_TOP + TOP_MARGIN):
        for x in range(57):
            seed = y * WIDTH + x
            if not visited[seed] and is_glyph_color(pixels[seed]) and component_is_digit(seed, pixels, visited):
                return {"crop": {"x": 0, "y": max(0, y - TOP_MARGIN), "w": WIDTH, "h": NUMBER_HEIGHT}, "reason": "ELEVATED_DIGIT_COMPONENT"}
    return {"crop": {"x": 0, "y": CALIBRATED_TOP, "w": WIDTH, "h": NUMBER_HEIGHT}, "reason": "CALIBRATED_NUMBER_POSITION"}
