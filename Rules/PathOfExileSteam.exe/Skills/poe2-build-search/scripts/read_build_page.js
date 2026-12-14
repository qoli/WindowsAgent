// Evaluate this function on a rendered public page. No requests or page changes.
() => {
  const { origin, pathname } = location;
  const observedAt = new Date().toISOString();
  if (origin === "https://mobalytics.gg" && /^\/poe-2\/builds\/[\w-]+\/?$/.test(pathname)) {
    const title = document.querySelector("h1")?.innerText.replace(/\s+/g, " ").trim();
    if (!title) return { error: "GUIDE_NEEDED" };
    const tabs = Array.from(document.querySelectorAll('[role="tablist"] [role="tab"]'));
    const names = nodes => [...new Set(nodes.map(e => e.innerText.trim()).filter(Boolean))];
    const selected = names(tabs.filter(e => e.getAttribute("aria-selected") === "true"));
    if (selected.length > 1 || (!selected.length && (tabs.length || location.search)))
      return { error: "VARIANT_AMBIGUOUS" };
    const variants = names(tabs);
    const author = document.querySelector('a[href*="/poe-2/profile/"]')?.innerText.trim();
    const entry = { title, observedAt, url: location.href };
    if (author) entry.author = author;
    if (selected.length) entry.variant = selected[0];
    const inspect = { op: "inspect", url: entry.url, observedAt, text: [title, ...variants].join("\n") };
    return { entry, variants, inspect, needsReview: true };
  }
  const report = { observedAt, entries: [], leads: [], skipped: 0 };
  if (origin === "https://poe.ninja" && /^\/poe2\/builds\/[\w-]+\/?$/.test(pathname)) {
    const league = document.title.match(/builds - (.+) - Path of Exile 2 - poe\.ninja$/i)?.[1];
    if (!league) return { error: "LEAGUE_NEEDED" };
    const prefix = pathname.replace(/\/$/, "") + "/character/";
    const links = document.querySelectorAll('tr a[href*="/character/"]');
    for (const a of Array.from(links).slice(0, 100)) {
      const row = a.closest("tr");
      const headers = Array.from(row.closest("table").querySelectorAll("th"),
        h => h.innerText.trim().split("\n")[0]);
      const levelCell = row.cells[headers.indexOf("Level")];
      const damageCell = row.cells[headers.indexOf("DPS")];
      const level = Number(levelCell?.innerText.trim());
      const ascendancy = levelCell?.querySelector("img[alt]")?.alt.trim();
      const skills = damageCell?.querySelectorAll("img[alt]");
      const skill = skills?.length === 1 && skills[0].alt.trim();
      if (a.origin !== origin || !a.pathname.startsWith(prefix) ||
          a.pathname.slice(prefix.length).split("/").length !== 2 ||
          !Number.isInteger(level) || level < 1 || level > 100 || !ascendancy || !skill) {
        report.skipped++;
        continue;
      }
      report.entries.push({
        url: origin + a.pathname, observedAt, league, level, ascendancy, skill,
        title: "Lv." + level + " " + ascendancy + " · " + skill,
      });
    }
    if (!report.entries.length) return { error: "PLAYER_ROWS_UNAVAILABLE", skipped: report.skipped };
    return report;
  }
  const directories = new Set([
    "https://maxroll.gg/poe2/build-guides",
    "https://mobalytics.gg/poe-2/builds",
  ]);
  const directory = (origin + pathname).replace(/\/$/, "");
  if (!directories.has(directory)) return { error: "UNSUPPORTED_INDEX" };
  const seen = new Set();
  for (const a of document.querySelectorAll("a[href]")) {
    const url = a.origin + a.pathname;
    if (!url.startsWith(directory + "/") || seen.has(url) ||
        !/^[\w-]+\/?$/.test(url.slice(directory.length + 1))) continue;
    const title = (a.getAttribute("aria-label") || a.innerText).trim().split("\n")[0];
    if (!title) continue;
    seen.add(url);
    report.leads.push({ url, title: title.slice(0, 220) });
    if (report.leads.length === 100) break;
  }
  return report.leads.length ? report : { error: "GUIDES_UNAVAILABLE" };
}
