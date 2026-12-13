package poe2market

import (
	"context"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var (
	searchToken = regexp.MustCompile("^[A-Za-z0-9_-]+$")
	listingID   = regexp.MustCompile("^[0-9a-f]{64}$")
)

func (p *provider) search(ctx context.Context, in obj) (obj, *failure) {
	payload, f := buildQuery(in)
	if f != nil {
		return nil, f
	}
	// Don't spend a search if we already know we cannot retrieve its rows.
	if f := p.cooldown("fetch"); f != nil {
		return nil, f
	}
	league := in["league"].(string)
	path := "search/poe2/" + url.PathEscape(league)
	var result struct {
		ID     string
		Result []string
		Total  *int
	}
	if f := p.request(ctx, "search", path, payload, &result); f != nil {
		return nil, f
	}
	searchedAt := stamp()
	if len(result.ID) > 4096 || !searchToken.MatchString(result.ID) || result.Total == nil ||
		result.Result == nil || *result.Total < len(result.Result) || (*result.Total > 0 && len(result.Result) == 0) {
		return nil, invalid()
	}
	ids := result.Result[:min(len(result.Result), sampleSize(in))]
	rows := make(map[string]*fetchRow, len(ids))
	for _, id := range ids {
		if _, exists := rows[id]; exists || !listingID.MatchString(id) {
			return nil, invalid()
		}
		rows[id] = nil
	}
	if len(ids) > 0 {
		var fetched struct{ Result []*fetchRow }
		fetchPath := "fetch/" + strings.Join(ids, ",") + "?query=" + url.QueryEscape(result.ID) + "&realm=poe2"
		if f := p.request(ctx, "fetch", fetchPath, nil, &fetched); f != nil {
			return nil, f
		}
		if fetched.Result == nil || len(fetched.Result) > len(ids) {
			return nil, invalid()
		}
		for _, r := range fetched.Result {
			if r == nil {
				continue
			}
			if old, ok := rows[r.ID]; !ok || old != nil || r.Item.ID != r.ID || r.Item.League != league || r.Item.Realm != "poe2" || r.Item.TypeLine == "" {
				return nil, invalid()
			}
			if _, err := time.Parse(time.RFC3339, r.Listing.Indexed); err != nil {
				return nil, invalid()
			}
			rows[r.ID] = r
		}
	}
	listings := []obj{}
	missing := []string{}
	for i, id := range ids {
		row := rows[id]
		if row == nil {
			missing = append(missing, id)
			continue
		}
		listings = append(listings, obj{
			"id": id, "rank": i + 1, "indexed": row.Listing.Indexed, "price": row.Listing.Price,
			"fee": row.Listing.Fee, "item": row.Item.item,
		})
	}
	out := evidence()
	out["league"], out["searchedAt"], out["searchId"] = league, searchedAt, result.ID
	out["searchUrl"] = tradeOrigin + "/trade2/" + path + "/" + result.ID
	out["status"] = payload["query"].(obj)["status"].(obj)["option"]
	out["sort"] = payload["sort"].(obj)["price"]
	out["total"], out["requested"], out["returned"] = *result.Total, len(ids), len(listings)
	out["listings"], out["missingIds"], out["coverage"] = listings, missing, "complete"
	if len(missing) > 0 {
		out["coverage"] = "partial"
	}
	return out, nil
}
