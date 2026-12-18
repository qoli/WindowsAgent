import { routeLabel, targets } from './campaign'
import { Icon } from './icons'
import { chapter, type Zone, type Catalog } from './model'

export function Connections({
  zone,
  catalog,
  choose,
}: {
  zone: Zone
  catalog: Catalog
  choose: (s: string) => void
}) {
  const exits = zone.events.filter((e) => e.to)
  const bosses = zone.events.filter((e) => e.kind === 'boss')
  return (
    <div className="connections">
      <div>
        <p>{chapter(zone.act)} · 區域連接圖</p>
        <h2>{zone.zh || zone.name}</h2>
        {bosses.map((b) => (
          <div className="guardian boss" key={b.name}>
            <Icon name="boss" />
            {b.zh || b.name}
          </div>
        ))}
        <nav aria-label="相鄰區域">
          {exits.flatMap((e) => {
            const ids = targets(catalog, e)
            if (!ids.length)
              return (
                <span className="unlisted" key={e.name}>
                  {e.zh || e.name}
                </span>
              )
            const label = routeLabel(zone, e, catalog)
            return ids.map((id) => (
              <button key={id} onClick={() => choose(id)}>
                <Icon name="exit" />
                <span>
                  {e.zh || e.name}
                  <small>
                    {label}
                    {ids.length > 1 ? ' · ' + id : ''}
                  </small>
                </span>
                <Icon name="next" size={17} />
              </button>
            ))
          })}
        </nav>
        <p>連線只表示區域相通，區內位置以 V9 實測為準。</p>
      </div>
    </div>
  )
}
