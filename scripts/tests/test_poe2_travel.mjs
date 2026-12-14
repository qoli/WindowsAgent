// node --test scripts/tests/test_poe2_travel.mjs
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import test from "node:test";
import vm from "node:vm";
import {randomUUID} from "node:crypto";

const source = readFileSync(new URL(
    "../../Rules/PathOfExileSteam.exe/Skills/poe2-travel-to-hideout/scripts/travel.js",
    import.meta.url), "utf8");

function element(innerText) {
    return {innerText, checkVisibility: () => true, getClientRects: () => [{}]};
}

function listing(id) {
    const button = {
        ...element("Travel to Hideout"), type: "button", clicks: 0,
        matches(selector) { return this.expired || (selector.includes(":disabled") && this.disabled); },
        closest: () => null,
        click() { this.clicks++; }
    };
    const nodes = {
        ".middle": element("Example Bow\nBow\nPhysical Damage: 11-23"),
        ".right .info .profile-link a": element("Example Seller"),
        '.right [data-field="price"]': element("Asking Price: \n1×Exalted Orb"),
        '.right [data-field="fee"]': element("Fee:  1,200"),
        ".right button.direct-btn": button
    };
    return {dataset: {id: id.repeat(64)}, button, nodes,
        querySelectorAll: selector => [nodes[selector]]};
}

function page() {
    const rows = [listing("a"), listing("b")];
    const account = element("Example Buyer");
    const filters = [element("PoE2 - Sample League"), element("Instant Buyout")];
    const window = {};
    window.top = window;
    const location = {origin: "https://www.pathofexile.com",
        pathname: "/trade2/search/poe2/Sample%20League/query", href: "page"};
    let now = 100;
    const context = vm.createContext({
        document: {querySelectorAll: selector => ({
            ".loggedInStatus a": [account],
            ".status-select .multiselect__single": filters,
            ".resultset > .row[data-id]": rows
        })[selector]},
        window, location, crypto: {randomUUID}, Date: {now: () => now},
        getComputedStyle: () => ({pointerEvents: "auto"}), setTimeout: () => {}
    });
    const run = (request) => vm.runInContext(
        "() => (\n" + source + "\n)(" + (JSON.stringify(request) ?? "") + ")", context)();
    return {run, rows, filters, account, location, expire: () => now += 60000};
}

function prepare(p) {
    const preview = p.run();
    assert.equal(preview.status, "PREVIEW");
    assert.equal(preview.listings.length, 2);
    const quote = preview.listings[1];
    assert.equal(quote.gold, "1200");
    assert.equal(quote.amount, "1");
    assert.equal(quote.currency, "Exalted Orb");
    assert.doesNotMatch(JSON.stringify(preview), /Seller|Buyer/);
    assert.ok(p.rows.every(row => row.button.clicks === 0));
    return {mode: "APPLY", previewId: preview.previewId, league: preview.league, id: quote.id};
}

test("exact listing survives reorder, dispatches once and never asserts arrival", () => {
    const p = page();
    const request = prepare(p);
    p.rows.reverse();
    const result = p.run(request);
    assert.equal(result.status, "CLICKED");
    assert.equal(result.arrival, "UNVERIFIED");
    assert.equal(p.run(request).error, "PREVIEW_REQUIRED");
    assert.deepEqual(p.rows.map(row => row.button.clicks), [1, 0]);
});

for (const [reason, change, error] of [
    ["wrong origin", p => p.location.origin += ".invalid", "WRONG_PAGE"],
    ["PoE1", p => p.location.pathname = "/trade/search/Standard/query", "WRONG_PAGE"],
    ["logout", p => p.account.innerText = "", "LOGIN_REQUIRED"],
    ["account", p => p.account.innerText = "Other", "CONTEXT_CHANGED"],
    ["query", p => p.location.href += "2", "CONTEXT_CHANGED"],
    ["league", p => p.filters[0].innerText = "PoE2 - Other", "SEARCH_MISMATCH"],
    ["not instant", p => p.filters[1].innerText = "Online", "SEARCH_MISMATCH"],
    ["expired", p => p.expire(), "PREVIEW_EXPIRED"],
    ["superseded", p => p.run(), "PREVIEW_REQUIRED"],
    ["missing", p => p.rows.pop(), "LISTING_NOT_UNIQUE"],
    ["duplicate", p => p.rows.push(listing("b")), "LISTING_NOT_UNIQUE"],
    ["replaced", p => p.rows[1] = listing("b"), "LISTING_CHANGED"],
    ["expired button", p => p.rows[1].button.expired = true, "TRAVEL_EXPIRED"],
    ["disabled", p => p.rows[1].button.disabled = true, "LISTING_CHANGED"],
    ["hidden", p => p.rows[1].button.checkVisibility = () => false, "LISTING_CHANGED"],
    ["wrong action", p => p.rows[1].button.innerText = "Direct Whisper", "LISTING_CHANGED"],
    ...[".middle", ".right .info .profile-link a", '.right [data-field="price"]',
        '.right [data-field="fee"]'].map(key =>
        [key, p => p.rows[1].nodes[key].innerText += "9", "LISTING_CHANGED"])
]) {
    test("stop before click on " + reason, () => {
        const p = page();
        const request = prepare(p);
        const original = [...p.rows];
        change(p);
        assert.equal(p.run(request).error, error);
        assert.ok([...original, ...p.rows].every(row => row.button.clicks === 0));
    });
}

test("ambiguous delivery consumes preview", () => {
    const p = page();
    const request = prepare(p);
    p.rows[1].button.click = () => { throw new Error("lost"); };
    assert.equal(p.run(request).status, "DELIVERY_UNKNOWN");
    assert.equal(p.run(request).error, "PREVIEW_REQUIRED");
});

test("empty results, expired listings and unsupported controls are distinct", () => {
    const p = page();
    for (const row of p.rows) row.button.disabled = true;
    assert.equal(p.run().error, "NO_ELIGIBLE_LISTINGS");
    for (const row of p.rows) row.button.expired = true;
    assert.equal(p.run().error, "TRAVEL_EXPIRED");
    p.rows.length = 0;
    assert.equal(p.run().error, "NO_LOADED_LISTINGS");
});

test("reject missing review, wrong ID and unreviewed league", () => {
    const p = page();
    assert.equal(p.run({mode: "APPLY"}).error, "PREVIEW_REQUIRED");
    assert.equal(p.run({...prepare(p), id: "c".repeat(64)}).error, "PREVIEW_REQUIRED");
    assert.equal(p.run({...prepare(p), league: "Other"}).error, "CONTEXT_CHANGED");
    assert.ok(p.rows.every(row => row.button.clicks === 0));
});
