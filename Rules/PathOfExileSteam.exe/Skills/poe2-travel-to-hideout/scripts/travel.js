// Browser function for CDP evaluate_script. No arguments means preview only.
(request = {mode: "PREVIEW"}) => {
    const key = Symbol.for("poe2-travel-to-hideout.preview");
    const pending = window[key];
    // A new preview supersedes the previous one. Consume before any click,
    // including synchronous event handlers and ambiguous delivery failures.
    delete window[key];
    const stop = error => ({status: "STOPPED", error});
    const apply = request?.mode === "APPLY";
    if (!apply && request?.mode !== "PREVIEW") return stop("INVALID_MODE");

    const one = (node, selector) => {
        const matches = node.querySelectorAll(selector);
        return matches.length === 1 ? matches[0] : null;
    };
    const visible = node => node?.checkVisibility({
        opacityProperty: true, visibilityProperty: true
    }) && node.getClientRects().length > 0;
    const read = node => visible(node) ? node.innerText.trim() : "";
    const path = location.pathname.match(/^\/trade2\/search\/poe2\/([^/]+)\/[^/]+\/?$/);
    if (location.origin !== "https://www.pathofexile.com" || window !== window.top || !path)
        return stop("WRONG_PAGE");
    const account = read(one(document, ".loggedInStatus a"));
    if (!account) return stop("LOGIN_REQUIRED");
    const selections = [...document.querySelectorAll(".status-select .multiselect__single")].map(read);
    const league = selections[0]?.replace(/^PoE2 - /, "");
    if (selections.length !== 2 || !league || encodeURIComponent(league) !== path[1] ||
        selections[1] !== "Instant Buyout") return stop("SEARCH_MISMATCH");

    const rows = [...document.querySelectorAll(".resultset > .row[data-id]")];
    if (new Set(rows.map(row => row.dataset.id)).size !== rows.length)
        return stop("LISTING_NOT_UNIQUE");
    const expired = row => one(row, ".right button.direct-btn")?.matches(".expired");
    const describe = row => {
        const id = row.dataset.id;
        const item = read(one(row, ".middle"));
        const seller = read(one(row, ".right .info .profile-link a"));
        const price = read(one(row, '.right [data-field="price"]'))
            .match(/^Asking Price:\s*(\d+(?:\.\d+)?)\s*×\s*(.+)$/);
        const fee = read(one(row, '.right [data-field="fee"]'))
            .match(/^Fee:\s*(\d{1,3}(?:,\d{3})+|\d+)$/);
        const button = one(row, ".right button.direct-btn");
        if (!/^[a-f0-9]{64}$/.test(id) || !item || !seller || !price || !fee ||
            read(button) !== "Travel to Hideout" || button.type !== "button" ||
            button.matches(":disabled, .disabled, .expired") || button.closest('[inert], [aria-disabled="true"]') ||
            getComputedStyle(button).pointerEvents === "none") return null;
        const quote = {id, item, amount: price[1], currency: price[2], gold: fee[1].replaceAll(",", "")};
        return {quote, seller, button};
    };

    if (!apply) {
        const entries = new Map();
        for (const row of rows) {
            const entry = describe(row);
            if (entry) entries.set(entry.quote.id, entry);
        }
        if (!rows.length) return stop("NO_LOADED_LISTINGS");
        if (rows.every(expired)) return stop("TRAVEL_EXPIRED");
        if (!entries.size) return stop("NO_ELIGIBLE_LISTINGS");
        const previewId = crypto.randomUUID();
        const expiresAt = Date.now() + 60000;
        window[key] = {previewId, expiresAt, account, league, url: location.href, entries};
        setTimeout(() => {
            if (window[key]?.previewId === previewId) delete window[key];
        }, 60000);
        return {status: "PREVIEW", previewId, league, expiresAt, loaded: rows.length,
            listings: [...entries.values()].map(entry => entry.quote)};
    }

    if (!pending || pending.previewId !== request.previewId || !pending.entries.has(request.id))
        return stop("PREVIEW_REQUIRED");
    if (Date.now() >= pending.expiresAt) return stop("PREVIEW_EXPIRED");
    if (pending.url !== location.href || pending.account !== account || pending.league !== league ||
        request.league !== league) return stop("CONTEXT_CHANGED");
    const matches = rows.filter(row => row.dataset.id === request.id);
    if (matches.length !== 1) return stop("LISTING_NOT_UNIQUE");
    if (expired(matches[0])) return stop("TRAVEL_EXPIRED");
    const current = describe(matches[0]);
    const previous = pending.entries.get(request.id);
    if (!current || previous.button !== current.button || previous.seller !== current.seller ||
        JSON.stringify(previous.quote) !== JSON.stringify(current.quote)) return stop("LISTING_CHANGED");
    try {
        current.button.click();
        return {status: "CLICKED", id: request.id, arrival: "UNVERIFIED"};
    } catch {
        return {status: "DELIVERY_UNKNOWN", id: request.id, arrival: "UNVERIFIED"};
    }
}
