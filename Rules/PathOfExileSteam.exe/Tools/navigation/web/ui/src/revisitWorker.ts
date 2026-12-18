import { wallShift } from './revisit'
import { tileDecoder } from './tiles'
import type { Frame } from './model'

export type Request = { old: NonNullable<Frame['tiles']>; fresh: NonNullable<Frame['tiles']> }

const readOld = tileDecoder(),
  readNew = tileDecoder()
self.onmessage = async ({ data }: MessageEvent<Request>) => {
  try {
    const old = await readOld(data.old)
    // The origin of a new visit is unrelated to the previous one. Tiles with
    // identical origins still belong to different coordinate systems.
    self.postMessage({ shift: wallShift(old, await readNew(data.fresh)) })
  } catch {
    self.postMessage({ failed: true })
  }
}
