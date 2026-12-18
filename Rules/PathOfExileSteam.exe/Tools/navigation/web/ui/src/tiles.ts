import type { Frame, Point } from './model'
type Tiles = NonNullable<Frame['tiles']>
export async function pixels(blob: Blob, [w, h]: Point) {
  const bitmap = await createImageBitmap(blob)
  try {
    if (bitmap.width !== w || bitmap.height !== h) throw Error('image-size')
    const ctx = new OffscreenCanvas(w, h).getContext('2d', { willReadFrequently: true })
    if (!ctx) throw Error('canvas')
    ctx.drawImage(bitmap, 0, 0)
    return ctx.getImageData(0, 0, w, h).data
  } finally {
    bitmap.close()
  }
}

export function tileDecoder() {
  let tiles = new Map<string, { mask: string; xy: Int32Array }>()
  async function decode({ mask, origin: [x, y] }: Tiles[number]) {
    const key = x + ',' + y + ',' + mask
    const saved = tiles.get(key)
    if (saved?.mask === mask) return [key, saved] as const
    const bytes = Uint8Array.from(atob(mask), (c) => c.charCodeAt(0))
    const raw = await pixels(new Blob([bytes], { type: 'image/png' }), [256, 256])
    const xy = []
    for (let i = 0; i < raw.length; i += 4) {
      // Palette entry 1 only. Transparent and blue (unseen edge) are not walls.
      if (raw[i + 3] === 255 && raw[i] > 220 && raw[i + 2] < 220) xy.push(x + ((i / 4) & 255), y + (i >> 10))
    }
    return [key, { mask, xy: new Int32Array(xy) }] as const
  }
  return async (input: Tiles) => {
    const fresh = new Map(await Promise.all(input.map(decode)))
    let count = 0
    for (const tile of fresh.values()) count += tile.xy.length
    const all = new Int32Array(count)
    let pos = 0
    for (const tile of fresh.values()) {
      all.set(tile.xy, pos)
      pos += tile.xy.length
    }
    tiles = fresh
    return all
  }
}
