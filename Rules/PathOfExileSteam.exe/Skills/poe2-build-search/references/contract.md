# Build search contract

Run `Rules/PathOfExileSteam.exe/Tools/harness.sh build-search` from the
checkout. Pass one UTF-8 JSON object on stdin, up to 2 MiB. The helper
accepts the operations below. It does not fetch URLs. The executing Harness
provides web access, private files, translations and the final recommendation.

## Plan and acquire

```json
{"op":"plan","query":{"mode":"discover","skill":"Lightning Arrow","stage":"campaign","patch":"1.0","level":18}}
```

Use the returned queries with the Harness web search tool. Review the
public terms before sending. Prefer the English skill name for discovery.
For localized inputs check PoE2DB first. Choose the actual league on
poe.ninja. A free-form player question is never a query string. For a
specific link open it directly. If discovery is unavailable, report the
missing provider and offer comparison of supplied evidence.

On an authorized rendered tab the optional browser function takes no
arguments. Evaluate its function expression after the document settles.
It performs no I/O or clicks.

- Maxroll and Mobalytics Build indexes return at most 100 `leads`. Open
  matching guides individually. Never submit a lead directly as a recommendation.
- A Mobalytics guide returns an entry skeleton and an `inspect` request
  with title and variant labels. Check the actual selected tab, title,
  author and guide body. Match its exact label against the level hints.
  Repeated labels on different tabs can overlap at a boundary. Keep both
  when ambiguous. Never attach one active variant URL to all variants.
- The English poe.ninja league table returns at most 100 rendered character
  links with level, ascendancy and a single displayed DPS skill. Retain
  `skipped` in gaps. Use the page's league filters. For Top Characters enter
  each observed row separately with a stable `row` identity and page URL.
  An error object indicates missing evidence. Stop and report it.
- For an individual article, player, GGG post or database entry use
  `{"op":"inspect","url":"…","observedAt":"…","text":"…"}` with the relevant
  visible text (at most 300,000 characters). This returns hints requiring
  review. Verify any patch found against the article's own header and
  change history. Check withdrawal notices separately. Omit unknown facts.
  Do not save page text, login headers or private account data.

## Compare

Use `op: search` with the same `query` and optional `entries`, `checks`,
`gaps` and `includeSaved`. The [example](search.json) is synthetic and
must never be used as current evidence. All timestamps are UTC ending in Z.

| Query mode | Additional top-level input |
| --- | --- |
| `discover` | None |
| `character` | `profile` with the matched v2 player-state output. Confirm the profile's age. Only character class, level, league, reported skills and equipped item names participate locally. |
| `similar` | `reference` with a reviewed entry including its main skill. Alternatives must share a skill or item. The reference itself is excluded. |

Optional query fields are `class`, `ascendancy`, `skill`, `author`, `league`,
`patch`, `stage` (campaign or endgame), `level` (1–100), `owned` (confirmed
item names), `goals` (consistent labels such as low-input, mapping or bossing)
and `budget` (integer amount and currency). The class and skill filters
refer to the requested target. Do not infer goals from popularity.

- Each of up to 150 entries needs `url`, `title`, `observedAt`. Other facts
  are optional unless noted. Use `class`, `ascendancy`, `league`, `skill`,
  `skills` (other skills), `items` (observed), `goals`, `stage`, `patch`
  and `cost` (same shape as budget, comparable league and scope only).
  Skip unsupported sources. Use HTTPS with no tracking or signed parameters.
- Guides may include `author`, `variant`, inclusive `minLevel` and
  `maxLevel`, `required` (mandatory item names) and `status` (maintained,
  unknown or withdrawn). Record one entry per stage. An activeVariantId
  query requires its visible variant label. URL, label and patch distinguish
  bookmarks. Retain the section fragment for navigation.
- Players require an observed `level`, `league`, `skill` and either
  `class` or `ascendancy`. Never assign a stage just from their level.
- Each check needs a source URL and `observedAt`. For a GGG PoE2 post
  supply `game: poe2`, its `patch` and optional `affected` names from the
  notes. Verify the actual game and patch text. PoE2DB checks need exactly
  one of `skill` or `item` matching the English URL slug, a `localized` name,
  and optionally the lowest confirmed usable `minLevel`. Never use a
  screenshot of one high-level gem as the minimum requirement.
- Each gap needs `source` (a plan source ID) and `reason`. Examples include
  a blocked site, absent character rows and partial coverage.

Read `guides`, `players`, `excluded`, `verification` and `gaps`. Results
are scoped to supplied evidence. Review unknowns before choosing. A series
match such as 1.0 against 1.0.1 is weaker than an exact match. Do not infer
a complete balance check, live prices or absence from the stash. A patch
change calls for manual review of the applicable notes. Examine source dates.
Reject outdated or withdrawn recommendations even when bookmarked.

## Private collection

The Harness supplies `POE2_BUILD_HOME` as an existing private directory
outside the checkout (owner-only on POSIX). No default directory is used.
The JSON file is `poe2-builds-v1.json`. Use separate homes for separate
private profiles. Never put a private directory in a public request.

| Operation | Input and effect |
| --- | --- |
| `list` | Read active ID and saved records, including archived entries. |
| `save` | One reviewed `entry`, optional private `note`. Returns the ID. No overwrite or implicit follow. |
| `follow` | Exact saved `id`. Replaces the previous selection only on explicit request. |
| `archive` | Exact saved `id`. Preserves the record and clears its selection if active. |
| `search` with `includeSaved: true` | Read relevant records locally. Saved-only entries carry a warning. A new search never changes the selection. |

A player-provided `https://pobb.in/<id>` reference requires explicit
`game: poe2` confirmation. Store reviewed metadata only. No PoB code
execution, import or remote dereferencing occurs. The collection holds up
to 250 records. Concurrent updates return `COLLECTION_BUSY`. Preserve
damaged collections and report `INVALID_COLLECTION`. Invalid or conflicting
inputs return nonzero with `error.code` on stderr. Do not consume partial
stdout, retry a write or substitute another source.
