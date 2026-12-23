package api_test

import (
	"context"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func init() {
	escrituras["POST /api/v1/user/design"] = struct{ api, web string }{"user.profile", "sesión, sobre la cuenta propia"}
	escrituras["POST /api/v1/orgs/{org}/design"] = struct{ api, web string }{"org.profile", "org.settings (dueño); con un token, org.profile marcado"}
}

type designSpy struct{ changed []string }

func (s *designSpy) Design(context.Context, store.User, *store.Organization) (api.DesignState, error) {
	return api.DesignState{Draft: true}, nil
}

func (s *designSpy) ChangeDesign(_ context.Context, u store.User, org *store.Organization, action string) (api.DesignState, error) {
	whose := "@" + u.Handle
	if org != nil {
		whose = org.Slug
	}
	s.changed = append(s.changed, whose+" "+action)
	return api.DesignState{Draft: true, Published: action == "publish"}, nil
}

// El diseño de una organización pide la marca y ser dueña; nadie llega al editor de otra.
func TestAPIDiseno(t *testing.T) {
	f := withAccounts(t)
	spy := &designSpy{}
	f.a.SetDesign(spy)
	const org, own = "/api/v1/orgs/acme/design", "/api/v1/user/design"
	for name, token := range map[string]string{
		"sin la marca": f.token(t, f.olga, f.olga, authz.OrgRead),
		"no es dueña":  f.token(t, f.ana, f.ana, authz.OrgRead, authz.OrgProfile),
	} {
		if code, _, _ := f.send("POST", org, token, `{"action":"publish"}`); code != 403 && code != 404 {
			t.Errorf("%s publica: %d", name, code)
		}
	}
	if code, _, _ := f.send("POST", own, f.token(t, f.ana, f.ana, authz.OrgRead), `{"action":"publish"}`); code != 403 {
		t.Errorf("perfil sin la marca: %d", code)
	}
	if len(spy.changed) != 0 {
		t.Fatalf("se llegó al editor sin permiso: %v", spy.changed)
	}
	olga := f.token(t, f.olga, f.olga, authz.OrgRead, authz.OrgProfile, authz.UserProfile)
	if code, obj, _ := f.send("POST", org, olga, `{"action":"publish"}`); code != 200 || obj["published"] != true {
		t.Errorf("publicar: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", own, olga, `{"action":"undo"}`); code != 200 {
		t.Errorf("perfil propio: %d %v", code, obj)
	}
	if len(spy.changed) != 2 || spy.changed[0] != "acme publish" || spy.changed[1] != "@olga undo" {
		t.Errorf("lo que llegó: %v", spy.changed)
	}
}
