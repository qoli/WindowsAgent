import { useEffect, useRef, useState } from 'react'
import { stateName, zoneName, type Catalog, type Frame } from './model'
import { Icon } from './icons'

const shortTime = new Intl.DateTimeFormat('zh-Hant', {
  hour12: false,
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
})
const modes: Record<string, string> = {
  HIDE: '小地圖被遮住',
  MAP: '正在查看大地圖',
  HUB: '城鎮',
  LOCK: '建立座標原點',
  EXPLORE: '探索',
  RETURN: '折返',
  STILL: '停留',
  RECHECK: '重新比對',
  NO_ROUTE: '暫無方向建議',
}
export function Signal({
  live,
  preview,
  resume,
  catalog,
}: {
  live: Frame
  preview: boolean
  resume: () => void
  catalog: Catalog
}) {
  const dialog = useRef<HTMLDialogElement>(null)
  const [open, setOpen] = useState(false)
  useEffect(() => {
    if (open) dialog.current?.showModal()
  }, [open])
  const fresh = live.at > 0 && ['live', 'hidden', 'paused', 'starting'].includes(live.status)
  const state = stateName[live.status] ?? '取樣異常'
  const zone = live.area ? catalog[live.area] : undefined
  const name = zone?.zh || zone?.name || zoneName(live.area)
  const summary = fresh ? 'V9 已連線' : 'V9 未連線'
  const role = live.player ? 'live' : fresh ? 'connected' : 'inactive'
  return (
    <div className="connection">
      {preview ? (
        <button className="return" onClick={resume}>
          預覽 · 返回即時
        </button>
      ) : null}
      <button
        className={'state ' + role}
        title={summary + ' · ' + state + ' · 點按查看來源'}
        aria-label="同步狀態"
        aria-haspopup="dialog"
        onClick={() => setOpen(true)}
      >
        <i />
        {!preview ? <span role="status">{state}</span> : null}
        <span className="hz">{fresh ? 'V9 · 1 Hz' : 'V9'}</span>
      </button>
      {open ? (
        <dialog
          ref={dialog}
          className="signal"
          aria-label="同步詳情"
          onCancel={() => setOpen(false)}
          onClick={(e) => {
            if (e.target === dialog.current) setOpen(false)
          }}
        >
          <div>
            <div className="row">
              <h2>{summary}</h2>
              <button aria-label="關閉" onClick={() => setOpen(false)}>
                <Icon name="close" />
              </button>
            </div>
            <dl>
              <dt>目前畫面</dt>
              <dd>{preview ? '手動預覽' : '跟隨遊戲區域'}</dd>
              <dt>遊戲區域</dt>
              <dd>
                {live.area ? name : '—'}
                {live.level ? ' · Lv. ' + live.level : ''}
              </dd>
              <dt>Client.txt</dt>
              <dd>{live.area || '—'}</dd>
              <dt>定位</dt>
              <dd>
                {state}
                {live.mode ? ' · ' + (modes[live.mode] || live.mode) : ''}
              </dd>
              <dt>相對座標</dt>
              <dd>{live.player ? live.player.join(', ') + ' px' : '—'}</dd>
              <dt>取樣時間</dt>
              <dd>{fresh ? shortTime.format(live.at) : '—'}</dd>
            </dl>
            <p>V9 透過獨立的 WGC 工作階段，每秒讀取一次右上角小地圖。位置從這段連續追蹤的起點算起。</p>
            {live.status === 'paused' ? <p>遊戲必須位於主螢幕前景，並以 2560 × 1440 全螢幕執行。</p> : null}
            {live.status === 'hidden' ? <p>關閉大地圖或傳送介面後會自動重新定位。</p> : null}
            {live.player ? (
              <p>箭頭代表 V9 建議方向。青色為探索，金色為折返，空心箭頭代表方向仍待確認。</p>
            ) : null}
            {preview ? (
              <button
                className="link"
                onClick={() => {
                  setOpen(false)
                  resume()
                }}
              >
                返回即時地圖
                <Icon name="next" size={16} />
              </button>
            ) : null}
          </div>
        </dialog>
      ) : null}
    </div>
  )
}
