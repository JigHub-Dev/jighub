package api_test

import (
	"net/http"
	"testing"

	"jighub/internal/authz"
)

func TestAPITemasSeguidos(t *testing.T) {
	f := setup(t)
	f.withCommunity()
	ana := f.token(t, f.ana, f.ana, authz.UserRead, authz.UserCommunity)
	lee := f.token(t, f.ana, f.ana, authz.UserRead)
	if code, obj, _ := f.send("PUT", "/api/v1/user/topics/agentes", lee, ""); code != http.StatusForbidden {
		t.Fatalf("sin user.community no se sigue: %d %v", code, obj)
	}
	if code, obj, _ := f.send("GET", "/api/v1/user/topics", "", ""); code != http.StatusUnauthorized {
		t.Fatalf("sin token: %d %v", code, obj)
	}
	for range 2 {
		if code, obj, _ := f.send("PUT", "/api/v1/user/topics/agentes", ana, ""); code != http.StatusOK || obj["following"] != true {
			t.Fatalf("seguir, y repetir: %d %v", code, obj)
		}
	}
	if _, _, rows := f.send("GET", "/api/v1/user/topics", ana, ""); len(rows) != 1 {
		t.Fatalf("un solo tema: %v", rows)
	}
	beto := f.token(t, f.beto, f.beto, authz.UserRead, authz.UserCommunity)
	if _, _, rows := f.send("GET", "/api/v1/user/topics", beto, ""); len(rows) != 0 {
		t.Fatalf("cada cuenta ve los suyos: %v", rows)
	}
	if code, obj, _ := f.send("DELETE", "/api/v1/user/topics/agentes", ana, ""); code != http.StatusOK || obj["following"] != false {
		t.Fatalf("dejar de seguir: %d %v", code, obj)
	}
	if _, _, rows := f.send("GET", "/api/v1/user/topics", ana, ""); len(rows) != 0 {
		t.Fatalf("ya no sigue nada: %v", rows)
	}
}
