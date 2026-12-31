-- Every check has its own snapshot. A matching item_key is a comparable
-- observation, not proof of ownership, a stash slot or a persistent game ID.
CREATE TABLE IF NOT EXISTS snapshots (
  check_id TEXT PRIMARY KEY,
  league TEXT NOT NULL,
  source TEXT NOT NULL CHECK(source IN ('clipboard','ocr','relay','memory')),
  observed_at TEXT NOT NULL,
  observed_us INTEGER NOT NULL,
  item_key TEXT,
  item_class TEXT, rarity TEXT, name TEXT, base TEXT,
  quantity INTEGER CHECK(quantity IS NULL OR quantity > 0),
  item_level INTEGER, quality INTEGER,
  advanced INTEGER, corrupted INTEGER, unidentified INTEGER,
  trigger TEXT, location TEXT, metrics_json TEXT,
  outcome TEXT NOT NULL DEFAULT 'pending',
  display_at TEXT, display_us INTEGER, provider TEXT, title TEXT, price TEXT,
  conditions TEXT, reference TEXT, note TEXT, reason TEXT,
  cached_from TEXT, response_id TEXT,
  unit_d REAL, subtotal_d REAL, rate_at TEXT
);
CREATE INDEX IF NOT EXISTS by_observation ON snapshots(observed_us DESC);
CREATE INDEX IF NOT EXISTS by_item ON snapshots(league,name,base,observed_us DESC);
CREATE INDEX IF NOT EXISTS by_base ON snapshots(league,base,rarity,observed_us DESC);
CREATE INDEX IF NOT EXISTS by_display ON snapshots(outcome,display_us DESC);
CREATE INDEX IF NOT EXISTS by_cache ON snapshots(league,source,item_key,display_us DESC)
  WHERE outcome='priced' AND item_key IS NOT NULL;

-- Exact source records remain available for replay, independent of summaries.
CREATE TABLE IF NOT EXISTS records (
  event_id TEXT PRIMARY KEY, check_id TEXT NOT NULL REFERENCES snapshots(check_id),
  kind TEXT NOT NULL, at TEXT NOT NULL, at_us INTEGER NOT NULL,
  payload TEXT NOT NULL,
  mirrored INTEGER NOT NULL DEFAULT 0 CHECK(mirrored IN (0,1))
);
CREATE INDEX IF NOT EXISTS by_check ON records(check_id,at_us,event_id);
CREATE INDEX IF NOT EXISTS by_kind ON records(kind,at_us DESC);
CREATE INDEX IF NOT EXISTS need_mirror ON records(mirrored) WHERE mirrored=0;
CREATE TABLE IF NOT EXISTS mirror_cursors (
  name TEXT PRIMARY KEY, inode INTEGER NOT NULL, offset INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS copies (
  check_id TEXT PRIMARY KEY REFERENCES snapshots(check_id),
  copied_at TEXT NOT NULL, raw_text TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS modifiers (
  check_id TEXT NOT NULL REFERENCES snapshots(check_id),
  position INTEGER NOT NULL, kind TEXT NOT NULL, text TEXT NOT NULL,
  PRIMARY KEY (check_id,position)
);
CREATE TABLE IF NOT EXISTS price_queries (
  event_id TEXT PRIMARY KEY REFERENCES records(event_id),
  check_id TEXT NOT NULL REFERENCES snapshots(check_id),
  at TEXT NOT NULL, provider TEXT NOT NULL, request_id TEXT,
  attempt INTEGER, widened TEXT, conditions TEXT, request_json TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS queries_for_check ON price_queries(check_id,attempt);
CREATE TABLE IF NOT EXISTS responses (
  event_id TEXT PRIMARY KEY REFERENCES records(event_id),
  check_id TEXT NOT NULL REFERENCES snapshots(check_id),
  at TEXT NOT NULL, provider TEXT NOT NULL, request_id TEXT, attempt INTEGER,
  match_count INTEGER, partial INTEGER, error TEXT,
  unit_d REAL, subtotal_d REAL, rate_at TEXT, details_json TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS responses_for_check ON responses(check_id,attempt);
CREATE TABLE IF NOT EXISTS offers (
  response_id TEXT NOT NULL REFERENCES responses(event_id),
  position INTEGER NOT NULL, currency TEXT NOT NULL, amount REAL NOT NULL CHECK(amount>0),
  PRIMARY KEY(response_id,position)
);
CREATE TABLE IF NOT EXISTS exchange_rates (
  league TEXT NOT NULL, currency TEXT NOT NULL,
  at_us INTEGER NOT NULL, retrieved_at TEXT NOT NULL,
  unit_d REAL NOT NULL CHECK(unit_d>0), provider TEXT NOT NULL,
  PRIMARY KEY(league,currency,at_us)
);
-- Raw offers remain in official order. Each smart sample is evaluated once
-- with its own conversion table, never later quotes or a different round.
CREATE TABLE IF NOT EXISTS reviewed_rounds (
  response_id TEXT PRIMARY KEY REFERENCES responses(event_id),
  plan_id TEXT NOT NULL, sampled_at TEXT, sampled_us INTEGER,
  reused INTEGER NOT NULL CHECK(reused IN (0,1)),
  comparable INTEGER NOT NULL CHECK(comparable BETWEEN 0 AND 10),
  converted INTEGER NOT NULL CHECK(converted BETWEEN 0 AND comparable),
  low_d REAL, median_d REAL, high_d REAL, rates_at TEXT,
  CHECK(median_d IS NULL OR (converted BETWEEN 5 AND 10 AND converted=comparable
    AND low_d>0 AND low_d<=median_d AND median_d<=high_d))
);
CREATE TABLE IF NOT EXISTS stash_slots (
  league TEXT NOT NULL, tab TEXT NOT NULL, slot TEXT NOT NULL,
  check_id TEXT NOT NULL REFERENCES snapshots(check_id),
  assigned_at TEXT NOT NULL,
  PRIMARY KEY(league,tab,slot)
);

-- Cached displays, errors and cancelled lookups cannot refresh cache age.
CREATE VIEW IF NOT EXISTS price_cache AS
SELECT * FROM (
  SELECT s.*,row_number() OVER (
    PARTITION BY league,source,item_key ORDER BY display_us DESC,observed_us DESC,check_id DESC
  ) AS recency
  FROM snapshots s WHERE outcome='priced' AND item_key IS NOT NULL
) WHERE recency=1;

CREATE VIEW IF NOT EXISTS latest_rates AS
SELECT league,currency,retrieved_at,unit_d,provider FROM (
 SELECT r.*,row_number() OVER(PARTITION BY league,currency ORDER BY at_us DESC) AS rn
 FROM exchange_rates r
) WHERE rn=1;

-- Pre-smart samples use the latest known exchange rates for analysis.
-- For reviewed rounds the original per-round rates and exclusions win.
CREATE VIEW IF NOT EXISTS sample_values AS
WITH converted AS (
  SELECT o.response_id,o.position,
    CASE WHEN o.currency='divine' THEN o.amount ELSE o.amount*r.unit_d END AS value_d,
    r.retrieved_at
  FROM offers o JOIN responses p ON p.event_id=o.response_id
  JOIN snapshots s ON s.check_id=p.check_id
  LEFT JOIN latest_rates r ON r.league=s.league AND r.currency=o.currency
), ranked AS (
  SELECT *,row_number() OVER(PARTITION BY response_id ORDER BY value_d,position) AS position_d,
         count(*) OVER(PARTITION BY response_id) AS n
  FROM converted
)
SELECT r.response_id, count(*) AS sample_count,coalesce(a.converted,count(value_d)) AS converted_count,
  CASE WHEN a.response_id IS NOT NULL THEN a.median_d
       WHEN count(value_d)=count(*) THEN
    avg(CASE WHEN position_d IN ((n+1)/2,(n+2)/2) THEN value_d END)
  END AS median_d,
  CASE WHEN a.response_id IS NOT NULL THEN a.rates_at ELSE min(retrieved_at) END AS converted_at
FROM ranked r LEFT JOIN reviewed_rounds a ON r.response_id=a.response_id
GROUP BY r.response_id;

CREATE VIEW IF NOT EXISTS valued_snapshots AS
SELECT s.*,v.sample_count,v.converted_count,
  CASE WHEN outcome='priced' AND rarity IS NOT 'quest' THEN
    CASE WHEN s.subtotal_d IS NOT NULL THEN s.subtotal_d
         WHEN coalesce(p.partial,0)=0 THEN v.median_d END
  END AS estimated_d,
  CASE WHEN outcome='priced' AND rarity IS NOT 'quest' THEN
    CASE WHEN s.subtotal_d IS NOT NULL THEN p.provider
         WHEN v.median_d IS NOT NULL AND p.partial=0
           AND json_extract(p.details_json,'$.projection.uncapped[1]')>v.median_d
           THEN 'official_comparison_ceiling'
         WHEN v.median_d IS NOT NULL AND p.partial=0 THEN 'official_sample_median' END
  END AS value_method,
  coalesce(s.rate_at,v.converted_at) AS conversion_at
FROM snapshots s LEFT JOIN responses p ON p.event_id=s.response_id
LEFT JOIN sample_values v ON v.response_id=s.response_id;

CREATE VIEW IF NOT EXISTS latest_items AS
SELECT * FROM (
  SELECT s.*, row_number() OVER (
    PARTITION BY league,source,coalesce(item_key,check_id)
    ORDER BY observed_us DESC,check_id DESC
  ) AS observation_rank,
  count(*) OVER (PARTITION BY league,source,coalesce(item_key,check_id)) AS times_checked
  FROM valued_snapshots s WHERE s.name IS NOT NULL
) WHERE observation_rank=1;

-- Materialize neither inventory nor a new quote when looking up past prices.
-- A copied stack of Divine Orbs can be valued by denomination alone even
-- when no quote made it to the screen. Never insert this into price_cache.
CREATE VIEW IF NOT EXISTS item_prices AS
SELECT s.check_id,s.league,s.name,s.base,s.item_class,s.rarity,s.quantity,
       s.source,s.item_key,s.observed_at,s.observed_us,s.location,s.outcome,
       s.item_level,s.quality,s.advanced,s.corrupted,s.unidentified,
       v.check_id AS price_check,v.display_at,v.price,v.provider,v.conditions,
       v.sample_count,v.conversion_at,
       CASE WHEN v.check_id IS NULL AND s.source='clipboard' AND s.rarity='currency'
            AND s.name=s.base AND s.name IN ('神聖石','Divine Orb') AND s.quantity>0
            THEN CAST(s.quantity AS REAL) ELSE v.estimated_d END AS estimated_d,
       CASE WHEN v.check_id IS NULL AND s.source='clipboard' AND s.rarity='currency'
            AND s.name=s.base AND s.name IN ('神聖石','Divine Orb') AND s.quantity>0
            THEN 'denomination' ELSE v.value_method END AS value_method
FROM snapshots s
LEFT JOIN price_cache c ON c.league=s.league AND c.source=s.source AND c.item_key=s.item_key
LEFT JOIN valued_snapshots v ON v.check_id=CASE WHEN s.item_key IS NULL AND s.outcome='priced'
                                               THEN s.check_id ELSE c.check_id END
WHERE s.name IS NOT NULL;

-- Only explicitly identified positions contribute to the stash valuation.
-- A repeat check of the same contents can reprice a slot without adding one.
CREATE VIEW IF NOT EXISTS stash_values AS
SELECT h.league,h.tab,h.slot,h.check_id AS assigned_check,h.assigned_at,
       s.name,s.base,s.rarity,s.quantity,s.source,s.item_key,
       s.price_check,s.display_at,s.price,s.estimated_d,s.value_method,s.conversion_at
FROM stash_slots h JOIN item_prices s ON s.check_id=h.check_id AND s.league=h.league;

CREATE VIEW IF NOT EXISTS stash_totals AS
SELECT league,tab,count(*) AS positions,count(estimated_d) AS priced,
       count(*)-count(estimated_d) AS unpriced,sum(estimated_d) AS estimated_d
FROM stash_values GROUP BY league,tab;
-- The snapshot Action owns its inventory. Observed copies are evidence only,
-- isolated from all user check, cache, portfolio and slot views.
CREATE TABLE IF NOT EXISTS scan_copies (
  event_id TEXT PRIMARY KEY, invocation_id TEXT NOT NULL,
  source TEXT NOT NULL CHECK(source='poe2/snapshot'),
  outcome TEXT NOT NULL CHECK(outcome='copy_only'),
  league TEXT NOT NULL, copied_at TEXT NOT NULL, copied_us INTEGER NOT NULL,
  item_key TEXT NOT NULL, raw_text TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS scan_by_run ON scan_copies(invocation_id,copied_us);
PRAGMA user_version=6;
