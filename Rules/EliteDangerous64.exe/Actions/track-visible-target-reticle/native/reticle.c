#include <math.h>
#include <limits.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

#ifdef _WIN32
#define EXPORT __declspec(dllexport)
#else
#define EXPORT
#endif

enum {
    width = 252, height = 176, words_per_row = (width + 31) / 32,
    min_radius = 40, max_radius = 52, outer = 57,
    travel = 28, seed_search = 8, grid_size = 2 * travel + 1,
    mode_separation = 12, max_modes = 8, min_contrast = 32,
    flow_residual = 10, stationary_residual = 6, occluded_leader_residual = 4,
    label_drift_x = 8, label_drift_y = 4,
    leader_max_below_label_top = 25,
    sector_count = 4, max_band_pixels = 220, bands = 3,
    label_rows = 16, label_tiles = 9, tile_width = 16,
    label_header = 4, label_words = label_header + label_rows * label_tiles,
    flow_cols = 4, flow_rows = 3, flow_points = flow_cols * flow_rows,
    patch_edge = 2, patch_step = 2, patch_size = 25, flow_record = 3 + patch_size,
    flow_words = flow_points * flow_record
};

enum {
    no_arc, seeded, tracked, label_mismatch, ambiguous, seed_label_unavailable, motion_mismatch,
    leader_disconnected
};

typedef struct {
    int32_t status, x, y, radius, contrast, label_score, label_tiles;
    int32_t flow_x, flow_y, flow_support, candidates, leader_connected;
    int32_t label[label_words], flow[flow_words];
} ReticleResult;

typedef struct {
    uint8_t orange[height * width], sky[height * width];
    uint32_t label[height][words_per_row];
} Planes;

typedef struct {
    int left, top, hint_x, hint_y;
    int label_left, label_top, label_right, label_bottom;
} Crop;

typedef struct { int x, y, radius, score; } Circle;
typedef struct { int x, y, support; } Flow;
typedef struct { int dx, dy, score, tiles; } LabelMatch;

typedef struct {
    int n[bands];
    int offset[bands][max_band_pixels];
} Sector;

static int low(int a, int b) { return a < b ? a : b; }
static int high(int a, int b) { return a > b ? a : b; }
static int square(int x) { return x * x; }

static void build_planes(Planes *planes, const uint32_t *pixels)
{
    memset(planes->label, 0, sizeof(planes->label));
    for (int y = 0; y < height; y++) {
        for (int x = 0; x < width; x++) {
            int i = y * width + x;
            uint32_t pixel = pixels[i];
            int red = (pixel >> 16) & 255, green = (pixel >> 8) & 255, blue = pixel & 255;
            int orange = high(0, low(red - blue, (5 * (green - blue)) / 2));
            planes->orange[i] = orange;
            planes->sky[i] = high(0, blue - red * 158 / 256);
            if (orange >= 105)
                planes->label[y][x / 32] |= UINT32_C(1) << (x % 32);
        }
    }
}

/* The label gap is in the upper right. Each retained radial sector compares
 * its bright rim with parallel strips on both sides in the very same crop. */
static int build_sectors(Sector sectors[sector_count], int radius)
{
    static const int starts[] = {8, 76, 144, 212};
    static const int ends[] = {74, 142, 210, 278};
    memset(sectors, 0, sizeof(Sector) * sector_count);
    for (int y = -outer; y <= outer; y++) {
        for (int x = -outer; x <= outer; x++) {
            double distance = sqrt(square(x) + square(y)) - radius;
            int band;
            if (fabs(distance) <= 1.25)
                band = 0;
            else if (fabs(distance + 3.5) <= 1.0)
                band = 1;
            else if (fabs(distance - 3.5) <= 1.0)
                band = 2;
            else
                continue;
            double angle = atan2(y, x) * (180.0 / 3.14159265358979323846);
            if (angle < 0)
                angle += 360;
            for (int i = 0; i < sector_count; i++) {
                Sector *sector = &sectors[i];
                if (angle >= starts[i] && angle < ends[i]) {
                    if (sector->n[band] == max_band_pixels)
                        return 0;
                    sector->offset[band][sector->n[band]++] = y * width + x;
                }
            }
        }
    }
    return 1;
}

static int arc_contrast(const uint8_t *center, const Sector sectors[sector_count])
{
    int first = 0, second = 0;
    for (int i = 0; i < sector_count; i++) {
        const Sector *sector = &sectors[i];
        int mean[bands] = {0};
        for (int band = 0; band < bands; band++) {
            for (int p = 0; p < sector->n[band]; p++)
                mean[band] += center[sector->offset[band][p]];
            mean[band] /= sector->n[band];
        }
        int contrast = mean[0] - (mean[1] + mean[2]) / 2;
        if (contrast > first) {
            second = first;
            first = contrast;
        } else if (contrast > second) {
            second = contrast;
        }
    }
    // One thin bright rim or a single isolated edge cannot supply two sectors.
    return second >= min_contrast / 2 ? (first + second) / 2 : 0;
}

static unsigned label_bits(const Planes *planes, int x, int y)
{
    if (x <= -tile_width || x >= width || y < 0 || y >= height)
        return 0;
    if (x < 0)
        return (planes->label[y][0] << -x) & 0xffffu;
    int word = x / 32, shift = x % 32;
    uint32_t bits = planes->label[y][word] >> shift;
    if (shift > 32 - tile_width && word + 1 < words_per_row)
        bits |= planes->label[y][word + 1] << (32 - shift);
    return bits & 0xffffu;
}

static int pop(unsigned bits) { return __builtin_popcount(bits); }

static int seed_label(const Planes *planes, const Crop *crop, Circle circle, int32_t *label)
{
    int left = crop->label_left - crop->left - 1;
    int top = crop->label_top - crop->top - 1;
    int bottom = crop->label_bottom - crop->top + 2;
    int label_width = low(crop->label_right - crop->label_left + 3, label_tiles * tile_width);
    if (left < circle.x + 16 || left > circle.x + 80 || top < circle.y - 48 ||
        label_width < tile_width || bottom - top < 5)
        return 0;

    // A stacked name ends near the rim's right-hand connection. Track the
    // lower line when the first line sits above the leader search window.
    if (circle.y > top + leader_max_below_label_top)
        top = high(top, bottom - label_rows);
    if (top > circle.y + 5)
        return 0;
    int label_height = low(bottom - top, label_rows);

    label[0] = circle.radius;
    label[1] = circle.score;
    label[2] = left - circle.x;
    label[3] = top - circle.y;
    int counts[label_tiles] = {0};
    for (int row = 0; row < label_height; row++) {
        for (int tile = 0; tile * tile_width < label_width; tile++) {
            int remaining = label_width - tile * tile_width;
            unsigned mask = label_bits(planes, left + tile * tile_width, top + row);
            if (remaining < tile_width)
                mask &= (UINT32_C(1) << remaining) - 1;
            label[label_header + row * label_tiles + tile] = mask;
            counts[tile] += pop(mask);
        }
    }
    int substantial = 0;
    for (int tile = 0; tile < label_tiles; tile++)
        substantial += counts[tile] >= 12;
    return substantial >= 2;
}

static LabelMatch find_label(const Planes *planes, int x, int y, int residual, const int32_t *label)
{
    int expected_x = x + label[2], expected_y = y + label[3];
    int known[label_tiles] = {0};
    for (int row = 0; row < label_rows; row++)
        for (int tile = 0; tile < label_tiles; tile++)
            known[tile] += pop(label[label_header + row * label_tiles + tile]);

    LabelMatch best = {0};
    for (int dy = -label_drift_y - residual; dy <= label_drift_y + residual; dy++) {
        for (int dx = -label_drift_x - residual; dx <= label_drift_x + residual; dx++) {
            int hits = 0, weight = 0, matched = 0;
            for (int tile = 0; tile < label_tiles; tile++) {
                if (known[tile] < 12)
                    continue;
                int overlap = 0, current = 0;
                for (int row = 0; row < label_rows; row++) {
                    unsigned now = label_bits(planes, expected_x + dx + tile * tile_width, expected_y + dy + row);
                    unsigned before = label[label_header + row * label_tiles + tile];
                    overlap += pop(now & before);
                    current += pop(now);
                }
                int support = current + known[tile];
                if (overlap * 200 >= 62 * support) {
                    matched++;
                    hits += overlap;
                    weight += support;
                }
            }
            if (matched < 2 || hits < 24)
                continue;
            int score = 2000 * hits / weight;
            if (matched > best.tiles || (matched == best.tiles && score > best.score))
                best = (LabelMatch){dx, dy, score, matched};
        }
    }
    return best;
}

/* Follow an eight-connected orange component from the lower-right rim to
 * the underline under the matched name. The small collar excludes the rest
 * of the display, including other visible arcs and most of the lettering. */
static int has_label_leader(const Planes *planes, Circle circle, int label_left, int label_top)
{
    enum { maximum_width = 176, maximum_height = 80 };
    int far = high(circle.x + circle.radius + 21, label_left + tile_width);
    int left = high(0, circle.x - circle.radius - 8), top = high(0, circle.y - 7);
    int w = low(width, far + 7) - left;
    int h = low(height, circle.y + circle.radius + 18) - top;
    if (w <= 0 || w > maximum_width || h <= 0 || h > maximum_height || far >= width)
        return 0;
    uint8_t visited[maximum_width * maximum_height] = {0};
    uint16_t queue[maximum_width * maximum_height];
    int head = 0, tail = 0;
    for (int row = 0; row < h; row++) {
        for (int col = 0; col < w; col++) {
            int x = left + col, y = top + row;
            int dx = x - circle.x, dy = y - circle.y;
            int distance = square(dx) + square(dy);
            if (distance < square(circle.radius - 3) || distance > square(circle.radius + 3) ||
                dy <= abs(dx) / 4 || planes->orange[y * width + x] < 26)
                continue;
            int cell = row * w + col;
            visited[cell] = 1;
            queue[tail++] = cell;
        }
    }
    while (head < tail) {
        int cell = queue[head++], col = cell % w, row = cell / w;
        int y = top + row;
        if (left + col >= far && y >= label_top + 9 && y <= label_top + leader_max_below_label_top)
            return 1;
        for (int yy = high(0, row - 1); yy <= low(h - 1, row + 1); yy++) {
            for (int xx = high(0, col - 1); xx <= low(w - 1, col + 1); xx++) {
                int neighbor = yy * w + xx;
                if (!visited[neighbor] && planes->orange[(top + yy) * width + left + xx] >= 26) {
                    visited[neighbor] = 1;
                    queue[tail++] = neighbor;
                }
            }
        }
    }
    return 0;
}

static int patch_texture(const uint8_t *sky, int x, int y, int32_t *values)
{
    int i = 0, minimum = 255, maximum = 0, dx = 0, dy = 0;
    for (int row = -patch_edge; row <= patch_edge; row++) {
        for (int col = -patch_edge; col <= patch_edge; col++) {
            int value = sky[(y + row * patch_step) * width + x + col * patch_step];
            minimum = low(minimum, value);
            maximum = high(maximum, value);
            if (col > -patch_edge)
                dx += abs(value - values[i - 1]);
            if (row > -patch_edge)
                dy += abs(value - values[i - 5]);
            values[i++] = value;
        }
    }
    return low(maximum - minimum, low(dx, dy) / 2);
}

static void capture_flow(const Planes *planes, const Crop *crop, int32_t *state)
{
    const int margin = patch_edge * patch_step;
    for (int row = 0; row < flow_rows; row++) {
        for (int col = 0; col < flow_cols; col++) {
            int32_t *point = state + (row * flow_cols + col) * flow_record;
            int x0 = high(margin, col * width / flow_cols);
            int y0 = high(margin, row * height / flow_rows);
            int x1 = low(width - margin, (col + 1) * width / flow_cols);
            int y1 = low(height - margin, (row + 1) * height / flow_rows);
            int32_t values[patch_size];
            point[0] = -1;
            point[2] = 15;
            for (int y = y0; y < y1; y += 3) {
                for (int x = x0; x < x1; x += 3) {
                    int texture = patch_texture(planes->sky, x, y, values);
                    if (texture > point[2]) {
                        point[0] = x + crop->left;
                        point[1] = y + crop->top;
                        point[2] = texture;
                        memcpy(point + 3, values, sizeof(values));
                    }
                }
            }
        }
    }
}

static int patch_error(const uint8_t *sky, int x, int y, const int32_t *values)
{
    const int margin = patch_edge * patch_step;
    if (x < margin || y < margin || x >= width - margin || y >= height - margin)
        return patch_size * 255 + 1;
    int i = 0, error = 0;
    for (int row = -patch_edge; row <= patch_edge; row++)
        for (int col = -patch_edge; col <= patch_edge; col++)
            error += abs((int)sky[(y + row * patch_step) * width + x + col * patch_step] - values[i++]);
    return error;
}

static Flow estimate_flow(const Planes *planes, const Crop *crop, const int32_t *previous)
{
    enum { step = 2, flow_grid = 2 * travel / step + 1 };
    Flow points[flow_points];
    int count = 0;
    for (int p = 0; p < flow_points; p++) {
        const int32_t *point = previous + p * flow_record;
        if (point[0] < 0 || point[0] >= 1920 || point[1] < 0 || point[1] >= 1080 ||
            point[2] < 16 || point[2] > 255)
            continue;
        int x = point[0] - crop->left, y = point[1] - crop->top;
        int grid[flow_grid * flow_grid];
        int best_error = patch_size * 255 + 1, best_x = 0, best_y = 0;
        for (int row = 0; row < flow_grid; row++) {
            for (int col = 0; col < flow_grid; col++) {
                int error = patch_error(planes->sky, x + col * step - travel,
                                        y + row * step - travel, point + 3);
                grid[row * flow_grid + col] = error;
                if (error < best_error) {
                    best_error = error;
                    best_x = col * step - travel;
                    best_y = row * step - travel;
                }
            }
        }
        int coarse_x = best_x, coarse_y = best_y;
        for (int dy = high(-travel, coarse_y - 1); dy <= low(travel, coarse_y + 1); dy++) {
            for (int dx = high(-travel, coarse_x - 1); dx <= low(travel, coarse_x + 1); dx++) {
                int error = patch_error(planes->sky, x + dx, y + dy, point + 3);
                if (error < best_error) {
                    best_error = error;
                    best_x = dx;
                    best_y = dy;
                }
            }
        }
        if (best_error > patch_size * high(3, point[2] / 6))
            continue;
        int second = patch_size * 255 + 1;
        for (int row = 0; row < flow_grid; row++)
            for (int col = 0; col < flow_grid; col++)
                if (square(col * step - travel - best_x) + square(row * step - travel - best_y) > 16)
                    second = low(second, grid[row * flow_grid + col]);
        if (second - best_error >= patch_size * 2)
            points[count++] = (Flow){best_x, best_y, 1};
    }

    Flow best = {0};
    int runner_up = 0;
    for (int i = 0; i < count; i++) {
        int x = 0, y = 0, support = 0;
        for (int j = 0; j < count; j++) {
            if (square(points[j].x - points[i].x) + square(points[j].y - points[i].y) <= 9) {
                support++;
                x += points[j].x;
                y += points[j].y;
            }
        }
        Flow cluster = {x / support, y / support, support};
        if (square(cluster.x - best.x) + square(cluster.y - best.y) > 9) {
            if (cluster.support > best.support)
                runner_up = high(runner_up, best.support);
            else
                runner_up = high(runner_up, cluster.support);
        }
        if (cluster.support > best.support)
            best = cluster;
    }
    return best.support >= 3 && best.support > runner_up ? best : (Flow){0};
}

static int rank_circle(Circle circle, int predicted_x, int predicted_y)
{
    return 8 * circle.score - square(circle.x - predicted_x) - square(circle.y - predicted_y);
}

static Circle refine(const Planes *planes, Circle seed, int lo, int hi, int predicted_x,
                     int predicted_y, const Sector (*kernels)[sector_count])
{
    Circle best = seed;
    for (int radius = lo; radius <= hi; radius++) {
        for (int dy = -1; dy <= 1; dy++) {
            for (int dx = -1; dx <= 1; dx++) {
                int x = seed.x + dx, y = seed.y + dy;
                if (x < outer || x >= width - outer || y < outer || y >= height - outer)
                    continue;
                Circle candidate = {x, y, radius, arc_contrast(planes->orange + y * width + x, kernels[radius - lo])};
                if (rank_circle(candidate, predicted_x, predicted_y) > rank_circle(best, predicted_x, predicted_y))
                    best = candidate;
            }
        }
    }
    return best;
}

static int valid_features(const int32_t *label, const int32_t *flow)
{
    if (label[0] < min_radius || label[0] > max_radius || label[1] < min_contrast ||
        label[1] > 255 || label[2] < 10 || label[2] > 86 || label[3] < -52 || label[3] > 9)
        return 0;
    for (int i = label_header; i < label_words; i++)
        if (label[i] < 0 || label[i] > 65535)
            return 0;
    for (int p = 0; p < flow_points; p++)
        for (int i = 3; i < flow_record; i++)
            if (flow[p * flow_record + i] < 0 || flow[p * flow_record + i] > 255)
                return 0;
    return 1;
}

/* Fixed C ABI owned by the Action package. Returns zero for a valid observation
 * (including a domain miss) and a negative value for a contract violation. */
EXPORT int32_t elite_reticle_track(const uint32_t *pixels, const int32_t *geometry,
                                  const int32_t *label, const int32_t *previous_flow,
                                  ReticleResult *output)
{
    if (!pixels || !geometry || !label || !previous_flow || !output)
        return -1;
    Crop crop = {geometry[0], geometry[1], geometry[2], geometry[3],
                 geometry[4], geometry[5], geometry[6], geometry[7]};
    if (crop.left < 0 || crop.left > 1920 - width || crop.top < 0 || crop.top > 1080 - height ||
        crop.hint_x < 0 || crop.hint_x >= width || crop.hint_y < 0 || crop.hint_y >= height)
        return -1;
    int is_seed = label[0] == 0;
    if (is_seed && (crop.label_left < 0 || crop.label_top < 0 || crop.label_right > 1920 ||
                    crop.label_bottom > 1080 || crop.label_left >= crop.label_right ||
                    crop.label_top >= crop.label_bottom))
        return -1;
    if (!is_seed && !valid_features(label, previous_flow))
        return -1;

    memset(output, 0, sizeof(*output));
    Planes planes;
    build_planes(&planes, pixels);

    int lo = is_seed ? min_radius : high(min_radius, label[0] - 3);
    int hi = is_seed ? max_radius : low(max_radius, label[0] + 3);
    Sector kernels[max_radius - min_radius + 1][sector_count];
    for (int radius = lo; radius <= hi; radius++)
        if (!build_sectors(kernels[radius - lo], radius))
            return -2;

    Flow flow = is_seed ? (Flow){0} : estimate_flow(&planes, &crop, previous_flow);
    output->flow_x = flow.x;
    output->flow_y = flow.y;
    output->flow_support = flow.support;
    int predict_x = crop.hint_x + flow.x, predict_y = crop.hint_y + flow.y;
    int residual = flow.support == 0 ? stationary_residual : flow_residual;
    LabelMatch match = is_seed ? (LabelMatch){0} : find_label(&planes, predict_x, predict_y, residual, label);
    int window = is_seed ? seed_search : travel;
    int x0 = high(outer, crop.hint_x - window), y0 = high(outer, crop.hint_y - window);
    int x1 = low(width - outer - 1, crop.hint_x + window);
    int y1 = low(height - outer - 1, crop.hint_y + window);
    Circle grid[grid_size * grid_size / 4 + grid_size + 1];
    int grid_count = 0;
    for (int y = y0; y <= y1; y += 2) {
        for (int x = x0; x <= x1; x += 2) {
            Circle best = {x, y, lo, 0};
            for (int radius = lo; radius <= hi; radius++) {
                int score = arc_contrast(planes.orange + y * width + x, kernels[radius - lo]);
                if (score > best.score)
                    best = (Circle){x, y, radius, score};
            }
            grid[grid_count++] = best;
        }
    }

    int threshold = is_seed ? min_contrast : high(min_contrast, label[1] * 44 / 100);
    int motion_supported = 0, label_supported = 0;
    for (int mode = 0; mode < max_modes; mode++) {
        Circle best = {0};
        int best_rank = INT_MIN;
        for (int i = 0; i < grid_count; i++) {
            Circle candidate = grid[i];
            if (candidate.score < threshold * 3 / 4)
                continue;
            int rank = rank_circle(candidate, predict_x, predict_y);
            if (rank > best_rank) {
                best_rank = rank;
                best = candidate;
            }
        }
        if (best_rank == INT_MIN)
            break;
        best = refine(&planes, best, lo, hi, predict_x, predict_y, kernels);
        for (int i = 0; i < grid_count; i++)
            if (square(grid[i].x - best.x) + square(grid[i].y - best.y) < square(mode_separation))
                grid[i].score = 0;

        if (best.score < threshold || abs(best.x - crop.hint_x) > window || abs(best.y - crop.hint_y) > window)
            continue;
        output->candidates++;
        if (is_seed) {
            if (!seed_label(&planes, &crop, best, output->label)) {
                output->status = seed_label_unavailable;
                return 0;
            }
            output->status = seeded;
            output->leader_connected = has_label_leader(&planes, best, best.x + output->label[2], best.y + output->label[3]);
        } else {
            int dx = predict_x - best.x, dy = predict_y - best.y;
            if (square(dx) + square(dy) > square(residual))
                continue;
            motion_supported++;
            int label_dx = dx + match.dx, label_dy = dy + match.dy;
            if (match.tiles == 0 || abs(label_dx) > label_drift_x || abs(label_dy) > label_drift_y)
                continue;
            label_supported++;
            int connected = has_label_leader(&planes, best, predict_x + label[2] + match.dx,
                                             predict_y + label[3] + match.dy);
            // An occulted underline needs stronger agreement between the
            // measured scene translation, the rim and the label position.
            if (!connected && (flow.support == 0 || square(dx) + square(dy) > square(occluded_leader_residual) ||
                               abs(label_dx) > 6 || abs(label_dy) > 3))
                continue;
            if (output->status == tracked) {
                output->status = ambiguous;
                return 0;
            }
            output->status = tracked;
            output->leader_connected = connected;
            output->label_score = match.score;
            output->label_tiles = match.tiles;
            memcpy(output->label, label, sizeof(output->label));
            output->label[2] += label_dx;
            output->label[3] += label_dy;
        }
        output->x = crop.left + best.x;
        output->y = crop.top + best.y;
        output->radius = best.radius;
        output->contrast = best.score;
        if (is_seed)
            break;
    }

    if (output->status == no_arc && output->candidates != 0)
        output->status = motion_supported == 0 ? motion_mismatch : (label_supported == 0 ? label_mismatch : leader_disconnected);
    if (output->status == seeded || output->status == tracked)
        capture_flow(&planes, &crop, output->flow);
    return 0;
}
