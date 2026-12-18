import { useState, useRef, useEffect } from 'react'
import {
  waypoint,
  type Point,
  identity,
  label,
  layers as layerNames,
  matches,
  type Zone,
  type Catalog,
  type Frame,
  type Transform,
  type Layers,
  type Layout,
} from './model'
import type { useMemory } from './useMemory'
import type { useRegistration } from './useRegistration'
import { hasTerrain } from './register'
import { objectiveText, targets } from './campaign'
import { Icon } from './icons'

interface Props {
  real: boolean
  joined: boolean
  startPair: () => void
  point: () => void
  reconnect: () => void
  lock?: Point
  unlock: () => void
  visit?: ReturnType<typeof useMemory>
  waiting: boolean
  fit: ReturnType<typeof useRegistration>
  resume: () => void
  pinned: boolean
  change: (p: Partial<Pick<Transform, 'angle' | 'flip' | 'ratio'>>) => void
  reset: () => void
  zone?: Zone
  frame: Frame
  layers: Layers
  toggle: (k: keyof Layers) => void
  variant: number
  changeVariant: (n: number) => void
  transform: Transform
  editing: boolean
  startEdit: () => void
  alpha: number
  setAlpha: (n: number) => void
  preview: boolean
  focus: (i: number) => void
  selected: string
  select: (s: string) => void
  catalog: Catalog
  choose: (id: string) => void
}

function Decoder({
  layouts,
  pick,
  layout,
}: {
  layouts: Layout[]
  pick: (i: number) => void
  layout: Layout
}) {
  const [branch, setBranch] = useState('')
  const choices = layouts
    .map((l, i) => ({ l, i }))
    .filter(({ l }) => l.image && l.mode !== 'note' && l.branch!.split('_').slice(0, -1).join('_') === branch)
  if (choices.length <= 1 && !branch && !choices.some(({ l }) => l.mode === 'clue')) return null
  return (
    <details className="decoder">
      <summary>比對入口線索</summary>
      {branch ? (
        <button className="link" onClick={() => setBranch(branch.split('_').slice(0, -1).join('_'))}>
          返回上一層
        </button>
      ) : null}
      <div className="thumbs">
        {choices.map(({ l, i }) => (
          <button
            key={l.image}
            aria-current={layout === l}
            onClick={() => {
              pick(i)
              if (l.mode === 'clue') setBranch(l.branch!)
            }}
          >
            <img loading="lazy" src={'/decoder/' + l.image} alt={label(l, i)} />
            <small>{label(l, i).split(' · ')[1]}</small>
          </button>
        ))}
      </div>
    </details>
  )
}

export function Inspector(p: Props) {
  const { zone, frame, selected, select, variant, changeVariant, transform: t, change: move } = p
  const layout = zone?.layouts[variant]
  const observed = frame.waypoints?.length === 1
  const point = waypoint(layout)
  const method = p.visit?.board?.method
  const result = p.fit?.kind === 'matched' ? p.fit.result : undefined
  const expanded = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (selected) expanded.current?.scrollIntoView({ block: 'nearest' })
  }, [selected])
  const source = zone ? 'https://poe2db.tw/tw/' + zone.slug : 'https://poe2db.tw/tw/'
  return (
    <aside aria-label="事件與圖層">
      <section>
        <h2>
          <Icon name="flag" />
          關鍵事件
        </h2>
        {zone ? (
          zone.events.map((e) => {
            const open = e.name === selected
            const pins =
              layout?.pins.filter(
                ([, k, s]) => !(t.aspect && p.joined && k === 'exit') && matches(e, k, s, zone),
              ) ?? []
            const pin = pins.length === 1 ? pins[0] : undefined
            const destinations = targets(p.catalog, e)
            const [reward, detail] = objectiveText(zone, e, p.catalog)
            return (
              <div className="entry" key={e.name} ref={open ? expanded : null}>
                <button
                  aria-expanded={open}
                  className={'objective ' + e.kind}
                  onClick={() => {
                    select(open ? '' : e.name)
                    if (!open && pin && window.innerWidth > 800) p.focus(pin[0])
                  }}
                >
                  <Icon name={e.kind} />
                  <span>
                    {e.name === 'Mysterious Campsite' ? '神秘營地' : e.name}
                    <small>
                      {reward}
                      {e.zh && e.name !== 'Mysterious Campsite' ? ' · ' + e.zh : ''}
                    </small>
                  </span>
                  <Icon name={open ? 'down' : 'next'} size={17} />
                </button>
                {open ? (
                  <div className="detail">
                    <span>
                      {pin
                        ? '公開參考位置 · 尚未確認'
                        : pins.length
                          ? '公開圖有多個候選位置'
                          : '沒有已核實的區內座標'}
                    </span>
                    {pin ? (
                      <button className="link mobile-focus" onClick={() => p.focus(pin[0])}>
                        查看參考位置
                        <Icon name="next" size={15} />
                      </button>
                    ) : null}
                    {pins.length > 1
                      ? pins.map(([idx], i) => (
                          <button key={idx} className="link" onClick={() => p.focus(idx)}>
                            查看候選位置 {i + 1}
                          </button>
                        ))
                      : null}
                    {detail ? <p>{detail}</p> : null}
                    {e.alias ? <p>地圖名稱 · {e.alias.filter(Boolean).join(' · ')}</p> : null}
                    {destinations.map((to) => (
                      <button key={to} className="link" onClick={() => p.choose(to)}>
                        預覽相鄰區域{destinations.length > 1 ? ' · ' + to : ''} <Icon name="out" size={15} />
                      </button>
                    ))}
                  </div>
                ) : null}
              </div>
            )
          })
        ) : (
          <p>{frame.area ? '此區域僅顯示 V9 實測資料。' : '尚未收到遊戲區域。'}</p>
        )}
        {zone && !zone.events.length ? <p>沒有已知事件</p> : null}
      </section>
      <section>
        <h2>
          <Icon name="layers" />
          圖層
        </h2>
        {(Object.keys(layerNames) as (keyof Layers)[]).map((k) => {
          const available =
            k === 'pins' ? Boolean(layout || !p.preview) : k === 'reference' ? Boolean(layout) : !p.preview
          return (
            <button
              role="switch"
              disabled={!available}
              aria-checked={available && p.layers[k]}
              key={k}
              className="layer"
              onClick={() => p.toggle(k)}
            >
              {layerNames[k]}
              <i />
            </button>
          )
        })}
      </section>
      <section>
        <h2>
          <Icon name="copy" />
          地形版本
        </h2>
        {p.visit?.board ? (
          <div className="registration recall">
            <div className="row">
              <span className={method ? 'resolved' : ''}>
                {p.visit.failure
                  ? '舊圖比對失敗'
                  : p.visit.prior
                    ? '等候共同地標'
                    : method === 'waypoint'
                      ? '傳送點已接回'
                      : method === 'walls'
                        ? '牆線已接回'
                        : method === 'manual'
                          ? '手動已接回'
                          : '切圖保留 10 分鐘'}
              </span>
              <button className="link" onClick={p.visit.clear} title="清除本區保存的地形和校準，保留本段實測">
                重置本區
              </button>
            </div>
            {p.visit.prior ? (
              <p>
                上次校準仍保留，看到同一傳送點或重疊牆線就能接回。
                <button className="link" onClick={p.reconnect}>
                  手動接回
                </button>
              </p>
            ) : null}
            {observed ? (
              <p>已辨認傳送點{point ? ' · 公開圖有對應位置' : layout ? ' · 此圖未標傳送點' : ''}</p>
            ) : null}
            {p.lock ? <p>地標已固定，旋轉、鏡像和縮放都會保持它的位置。</p> : null}
          </div>
        ) : null}
        {zone && layout ? (
          <>
            <div className="dropdown">
              <select
                aria-label="地形版本"
                value={variant}
                onChange={(e) => changeVariant(Number(e.target.value))}
              >
                {zone.layouts.map((l, i) => (
                  <option key={i} value={i}>
                    {label(l, zone.layouts.slice(0, i).filter((m) => m.source === l.source).length)}
                  </option>
                ))}
              </select>
              <Icon name="down" />
            </div>
            {p.real && zone.layouts.some(hasTerrain) ? (
              <div className="registration">
                <div className="row">
                  <span className={result?.strong ? 'resolved' : ''}>
                    {p.fit?.kind === 'working'
                      ? '比對地形中'
                      : p.fit?.kind === 'failed'
                        ? '無法比對'
                        : p.fit?.kind === 'insufficient'
                          ? '地形線索不足'
                          : result?.best.route
                            ? '傳送點對齊 · 地標推估'
                            : result?.strong
                              ? '自動疊合'
                              : result
                                ? p.waiting
                                  ? '地形未吻合'
                                  : '試疊 · 待確認'
                                : hasTerrain(layout)
                                  ? '手動調整'
                                  : '手動選圖'}
                  </span>
                  {p.pinned || p.fit?.kind === 'failed' ? (
                    <button className="link" onClick={p.resume}>
                      恢復自動
                    </button>
                  ) : (
                    <small>自動選版</small>
                  )}
                </div>
                {result?.best.route ? (
                  <p>依傳送點與已走過的彎道對齊 Qutm，疊圖只標頭目方向。選「分開」可看完整路線。</p>
                ) : result ? (
                  <p>
                    {result.best.anchored ? '傳送點對齊 · ' : ''}
                    {t.flip ? '左右鏡像 · ' : ''}
                    {t.angle}° · {t.ratio.toFixed(2)} 倍 ·{' '}
                    <span title="實測牆線取樣點中，距離公開牆線小於 10 個小地圖像素的比例">
                      {Math.round(result.best.support * 100)}% 牆線相符
                    </span>
                  </p>
                ) : null}
                {!p.fit && hasTerrain(layout) ? <p>位置已固定，恢復自動後會重新比對。</p> : null}
                {p.fit?.kind === 'failed' ? <p>參考圖比對失敗，可重新嘗試或手動校準。</p> : null}
                {p.fit?.kind === 'insufficient' ? <p>再探索一段，或用地標校準。</p> : null}
                {result && !result.strong && !result.best.route ? (
                  <p>
                    {p.waiting ? '先顯示實測圖。可試疊或以地標校準。' : '目前只供對照，可微調或繼續探索。'}
                  </p>
                ) : null}
              </div>
            ) : null}
            {!p.fit && (!p.real || !hasTerrain(layout)) ? (
              <p>
                {layout.mode === 'clue'
                  ? '入口線索，請比對小地圖。'
                  : layout.mode === 'note'
                    ? '分段提示'
                    : p.preview
                      ? '公開參考 · 預覽模式'
                      : !p.joined
                        ? '公開參考 · 尚未疊合'
                        : t !== identity
                          ? '手動調整 · 位置僅供參考'
                          : '參考位置，尚未校準'}
              </p>
            ) : null}
            <div className="refControls">
              <button
                title="旋轉 90°"
                aria-label="旋轉參考圖"
                onClick={() => move({ angle: (t.angle + 90) % 360 })}
              >
                <Icon name="rotate" size={19} />
              </button>
              <button
                title="左右鏡像"
                aria-label="左右鏡像"
                aria-pressed={t.flip}
                onClick={() => move({ flip: !t.flip })}
              >
                <Icon name="flip" size={19} />
              </button>
              {p.real ? (
                <button aria-pressed={p.editing} disabled={!p.layers.reference} onClick={p.startEdit}>
                  {p.editing ? '完成' : '疊圖微調'}
                </button>
              ) : null}
              <button disabled={t === identity && !p.joined} onClick={p.reset}>
                重設對齊
              </button>
            </div>
            {p.real ? (
              <div className="refControls fit-tools">
                <button onClick={p.lock ? p.unlock : p.point}>
                  {p.lock ? '解除固定' : observed || point ? '傳送點校準' : '單點校準'}
                </button>
                <button onClick={p.startPair}>兩點校準</button>
                {p.joined && result ? <button onClick={() => move({})}>固定疊圖</button> : null}
              </div>
            ) : null}
            {!(t.aspect && p.joined) ? (
              <label className="opacity">
                透明度
                <input
                  type="range"
                  aria-label="參考圖透明度"
                  min="0"
                  max="90"
                  step="5"
                  value={Math.round((1 - p.alpha) * 100)}
                  onChange={(e) => p.setAlpha(1 - Number(e.target.value) / 100)}
                />
              </label>
            ) : null}
            {layout.image ? (
              <a className="original" href={'/decoder/' + layout.image} target="_blank" rel="noreferrer">
                查看原圖 <Icon name="out" size={15} />
              </a>
            ) : null}
            {zone.layouts.some((l) => l.image) ? (
              <Decoder layout={layout} layouts={zone.layouts} pick={changeVariant} />
            ) : null}
          </>
        ) : (
          <p>{zone ? '此區域未收錄公開地形。出口清單只表示區域相連。' : '等待可用的劇情地形。'}</p>
        )}
        {zone && !layout && !p.preview && frame.area ? (
          <button className="link routes" onClick={() => p.choose(frame.area!)}>
            查看區域連接圖
            <Icon name="next" size={15} />
          </button>
        ) : null}
      </section>
      <footer>
        <details>
          <summary>
            資料來源 <Icon name="out" size={18} />
          </summary>
          <a href={source} target="_blank" rel="noreferrer">
            PoE2DB · {zone?.zh || zone?.name || '區域'}
          </a>
          <a href="https://poe2db.tw/tw/Quest" target="_blank" rel="noreferrer">
            PoE2DB · 任務獎勵
          </a>
          {zone?.act === 5 ? (
            <a href="https://raiddex.com/en/path-of-exile-2/guides/act-5" target="_blank" rel="noreferrer">
              Raiddex · 第五章路線
            </a>
          ) : null}
          <a
            href="https://github.com/Lailloken/Exile-UI/wiki/Act%E2%80%90Decoder"
            target="_blank"
            rel="noreferrer"
          >
            Lailloken · Act-Decoder
          </a>
          <a href="/decoder/LICENSE.txt" target="_blank" rel="noreferrer">
            Act-Decoder · MIT
          </a>
          <a
            href="https://github.com/Vyary/qutm/blob/f99941367db57617e15017c3ed74d92a0c7eeaba/src/assets/layouts.json"
            target="_blank"
            rel="noreferrer"
          >
            Qutm · 地標圖（已轉換）
          </a>
          <a
            href="https://github.com/Vyary/qutm/blob/f99941367db57617e15017c3ed74d92a0c7eeaba/LICENSE"
            target="_blank"
            rel="noreferrer"
          >
            Qutm · Apache 2.0
          </a>
          <a href="https://mobalytics.gg/poe-2/guides/campaign-layout-act-1" target="_blank" rel="noreferrer">
            Campaign Codex · Mobalytics
          </a>
          <p>
            V9 · WGC 小地圖
            <br />
            Client.txt · {frame.area ?? '—'}
          </p>
        </details>
      </footer>
    </aside>
  )
}
