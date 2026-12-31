#!/usr/bin/env bash
set -euo pipefail

root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)"
skills="$root/../Skills"
client="$root/../../../.agents/skills/use-windows-pc/scripts"
if [[ "$#:${1:-}:${2:-}" == 2:stash-organize:collect ]]; then
  PYTHONPATH="$root" exec python3 -B "$skills/poe2-items/scripts/stash_organize.py" collect
fi
if [[ "${1:-}" == stash-swap ]]; then
  shift
  case "$#:${1:-}" in
    1:plan|1:verify) ;;
    1:apply|1:recover) source "$client/resolve-pc.sh" ;;
    *) echo 'Usage: harness.sh stash-swap {plan|apply|recover|verify} < request.json' >&2; exit 2 ;;
  esac
  PYTHONPATH="$root:$client" exec python3 -B "$skills/poe2-stash-swap/scripts/stash_plan.py" "$@"
fi
if [[ "${1:-}" == price-history ]]; then
  shift
  exec python3 -B "$skills/poe2-price-history/scripts/price_history.py" "$@"
fi
if [[ "${1:-}" == market-way ]]; then
  shift
  exec python3 -B "$skills/poe2-market-way/scripts/way.py" "$@"
fi
if [[ "${1:-}" == market-radar ]]; then
  shift
  exec python3 -B "$skills/poe2-market-radar/scripts/radar.py" "$@"
fi
if [[ "${1:-}" == snapshot ]]; then
  shift
  if [[ "${1:-}" != --status && "${1:-}" != --status=* && "${1:-}" != --index-names && "${1:-}" != --visible-names ]]; then
    source "$client/resolve-pc.sh"
  fi
  PYTHONPATH="$root:$client" exec python3 -B "$skills/poe2-snapshot/scripts/poe2_snapshot.py" "$@"
fi
case "$#:${1:-}" in
  1:map)
    exec python3 -B "$root/poe2_map.py" map ;;
  1:map-refresh)
    source "$client/resolve-pc.sh"
    PYTHONPATH="$root:$client" exec python3 -B "$root/poe2_map.py" map-refresh ;;
  1:profile)
    PYTHONPATH="$root" exec python3 -B "$skills/poe2-player-profile/scripts/poe2_ggg.py" ;;
  1:player-state|1:build-progress)
    # Local composition must work without a configured PC, Pillow or network.
    PYTHONPATH="$skills/poe2-player-profile/scripts:$skills/poe2-skill-links/scripts:$skills/poe2-build-progress/scripts:$skills/poe2-build-search/scripts" \
      exec python3 -B "$root/poe2_offline.py" "$1" ;;
  1:build-search)
    PYTHONPATH="$root" exec python3 -B "$skills/poe2-build-search/scripts/poe2_build_search.py" ;;
  1:crafting)
    exec bun --no-install "$skills/poe2-crafting/scripts/run.mjs" ;;
  1:simulate-setup)
    PYTHONPATH="$root" exec python3 -B "$skills/poe2-simulator/scripts/pob_runtime.py" ;;
  1:dps|1:simulate)
    script=poe2_dps.py
    if [[ "$1" == simulate ]]; then script=poe2_simulator.py; fi
    PYTHONPATH="$root:$skills/poe2-player-profile/scripts" \
      exec python3 -B "$skills/poe2-simulator/scripts/$script" ;;
  1:exchange)
    exec bun --no-install "$skills/poe2-exchange/scripts/run.mjs" ;;
  1:market)
    PYTHONPATH="$root" exec python3 -B "$skills/poe2-market/scripts/poe2_market.py" ;;
  1:travel)
    PYTHONPATH="$root" exec python3 -B "$skills/poe2-travel-to-hideout/scripts/poe2_travel.py" ;;
  1:stash-organize) script="$skills/poe2-items/scripts/stash_organize.py" ;;
  1:stash-sale) script="$skills/poe2-items/scripts/stash_sale.py" ;;
  1:merchant-quick-place) script="$root/poe2_merchant_quick.py" ;;
  1:merchant-sell) script="$root/poe2_merchant_sell.py" ;;
  1:merchant-list) script="$root/poe2_merchant.py" ;;
  1:vendor) script="$root/poe2_vendor.py" ;;
  1:gems) script="$root/poe2_transfer.py" ;;
  1:items)
    source "$client/resolve-pc.sh"
    PYTHONPATH="$root:$client" exec python3 -B "$skills/poe2-items/scripts/poe2_items.py" ;;
  1:withdraw-waystones) script="$skills/poe2-snapshot/scripts/poe2_waystones.py" ;;
  1:withdraw-socketable) script="$root/poe2_socketable.py" ;;
  1:ui) script="$root/poe2_ui.py" ;;
  1:currency) script="$skills/poe2-snapshot/scripts/poe2_currency.py" ;;
  1:endgame) script="$skills/poe2-snapshot/scripts/poe2_endgame.py" ;;
  1:guild-snapshot) script="$skills/poe2-snapshot/scripts/poe2_snapshot.py" ;;
  *) echo 'Usage: harness.sh {map|map-refresh|profile|player-state|build-progress|build-search|crafting|simulate-setup|simulate|dps|exchange|market|market-way|market-radar|price-history|travel|ui|stash-sale|stash-organize|stash-swap|vendor|merchant-list|merchant-quick-place|merchant-sell|gems|items|withdraw-waystones|withdraw-socketable|currency|endgame|snapshot|guild-snapshot} < request.json' >&2; exit 2 ;;
esac

# Use the same configured host as the PC Skill.
source "$client/resolve-pc.sh"
if [[ "$1" == guild-snapshot ]]; then
  PYTHONPATH="$root:$client" exec python3 -B "$script" --guild
fi
PYTHONPATH="$root:$client" exec python3 -B "$script"
