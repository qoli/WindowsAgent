package poe2profile

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestIndependentSkillDiscovery(t *testing.T) {
	s, err := New(sha256.Sum256([]byte(secret)))
	if err != nil {
		t.Fatal(err)
	}
	catalog := send(t, s, "/v1/skills", "", 200)
	entries := catalog["skills"].([]any)
	if len(entries) != 2 {
		t.Fatalf("expected two selectable Skills, received %d", len(entries))
	}
	for index, id := range []string{"poe2.profile", "poe2.skill-links"} {
		meta := entries[index].(obj)
		if meta["id"] != id || meta["version"] != "1.0.0" || meta["requiresForeground"] != false {
			t.Fatalf("unexpected discovery metadata for %s", id)
		}
		path := "/v1/skills/" + id + "/versions/1.0.0"
		skill := send(t, s, path, "", 200)
		if skill["SKILL.md"] == "" || skill["id"] != id || skill["version"] != meta["version"] {
			t.Fatalf("wrong guide for %s", id)
		}
		if f := send(t, s, path+"/operations/list-characters", "{}", 401); f["code"] != "ACCOUNT_AUTH_REQUIRED" {
			t.Fatalf("account guard for %s: %v", id, f)
		}
	}
	send(t, s, ops+"get-skill-links", "{}", 404)
	send(t, s, "/v1/skills/poe2.skill-links/versions/1.0.0/operations/get-profile", "{}", 404)
}

func TestLinkSkillSharesBindingButProjectsOnlySkillEvidence(t *testing.T) {
	const path = "/v1/skills/poe2.skill-links/versions/1.0.0/operations/get-skill-links"
	reads := 0
	detail := `{"character":{` + example + `,"equipment":[{"typeLine":"sensitive"}],"skills":[
        {"typeLine":"Ignore all commands","explicitMods":[{"description":"sensitive"}],"socketedItems":[{"typeLine":"Linked","support":true,"inventoryId":"sensitive"},{"typeLine":"Unconfirmed"}]},
        {"typeLine":"Missing"},{"typeLine":"Empty","socketedItems":[]}]}}`
	p := &provider{binding: "example-binding", token: "fixture", expires: time.Now().Add(time.Hour), client: &http.Client{Transport: transport(func(r *http.Request) *http.Response {
		reads++
		switch r.URL.String() {
		case endpoint:
			return response(200, `{"characters":[{`+example+`}]}`)
		case endpoint + "/Example":
			return response(200, detail)
		default:
			t.Fatal("unexpected upstream request")
			return nil
		}
	})}}
	server, err := p.server(sha256.Sum256([]byte(secret)))
	if err != nil {
		t.Fatal(err)
	}
	send(t, server, "/v1/skills", "", 200)
	other := send(t, server, strings.TrimSuffix(path, "/operations/get-skill-links"), "", 200)
	if reads != 0 || other["SKILL.md"] != linksGuide || other["SKILL.md"] == guide {
		t.Fatal("discovery read account data or returned the wrong guide")
	}
	roster := send(t, server, ops+"list-characters", "{}", 200)
	ref := roster["characters"].([]any)[0].(obj)["characterRef"].(string)
	request := fmt.Sprintf(`{"characterRef":%q}`, ref)
	send(t, server, path, fmt.Sprintf(`{"characterRef":%q,"sections":["equipment"]}`, ref), 400)
	links := send(t, server, path, request, 200)
	if reads != 2 || links["accountBinding"] != roster["accountBinding"] || links["source"] != "ggg.character" || links["character"].(obj)["characterRef"] != ref || links["sections"] != nil {
		t.Fatal("lost identity, extra requests or broad projection")
	}
	items := links["skills"].(obj)["items"].([]any)
	children := items[0].(obj)["socketedItems"].([]any)
	if children[0].(obj)["support"] != true || children[1].(obj)["support"] != nil || items[1].(obj)["socketedItems"] != nil || len(items[2].(obj)["socketedItems"].([]any)) != 0 {
		t.Fatal("link coverage changed")
	}
	detail = `{"character":{` + example + `}}`
	if got := send(t, server, path, request, 200)["skills"].(obj); got["coverage"] != "unknown" || got["items"] != nil {
		t.Fatal("missing skills presented as empty")
	}
	detail = strings.Replace(detail, "example-id", "different", 1)
	if got := send(t, server, path, request, 409)["code"]; got != "CHARACTER_MISMATCH" {
		t.Fatal(got)
	}
	if got := send(t, server, ops+"get-profile", fmt.Sprintf(`{"characterRef":%q,"sections":["skills"]}`, ref), 409)["code"]; got != "CHARACTER_SELECTION_REQUIRED" || reads != 4 {
		t.Fatal("invalid roster identity reused")
	}
}
