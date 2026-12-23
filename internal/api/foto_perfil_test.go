package api_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/png"
	"net/http"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/community"
)

func init() {
	const web = "la propia cuenta"
	escrituras["PUT /api/v1/user/avatar"] = struct{ api, web string }{"user.profile", web}
	escrituras["DELETE /api/v1/user/avatar"] = struct{ api, web string }{"user.profile", web}
}

// Cada cuenta pone y quita solo su foto; sin el permiso no se toca. Ocultar el perfil es de una persona.
func TestFotoYPerfilOcultoSoloLosPropios(t *testing.T) {
	m := withAccounts(t)
	ctx := context.Background()
	m.a.SetCommunity(api.CommunityTools{Com: community.New(m.pool, m.q)})
	m.a.SetAvatar(api.AvatarTools{Upload: true})
	var pic bytes.Buffer
	if err := png.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 40, 40))); err != nil {
		t.Fatal(err)
	}
	body := `{"content_base64":"` + base64.StdEncoding.EncodeToString(pic.Bytes()) + `"}`
	ana := m.token(t, m.ana, m.ana, authz.UserRead, authz.UserProfile)
	beto := m.token(t, m.beto, m.beto, authz.UserRead, authz.UserProfile)
	plain := m.token(t, m.ana, m.ana, authz.UserRead)
	bot := m.token(t, m.bot, m.ana, authz.UserRead, authz.UserProfile)
	photos := func(handle string) int {
		t.Helper()
		var n int
		if err := m.pool.QueryRow(ctx, `SELECT count(*) FROM avatars a JOIN users u ON u.id = a.user_id WHERE u.handle = $1`, handle).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	const route = "/api/v1/user/avatar"
	if code, obj, _ := m.send("PUT", route, plain, body); code != http.StatusForbidden {
		t.Fatalf("sin permiso: %d %v", code, obj)
	}
	if code, obj, _ := m.send("PUT", route, ana, body); code != http.StatusOK || photos("ana") != 1 {
		t.Fatalf("poner: %d %v", code, obj)
	}
	// Quitar «la foto» desde otra cuenta, o desde el agente de Ana, solo toca la suya.
	for _, other := range []string{beto, bot} {
		if code, obj, _ := m.send("DELETE", route, other, ""); code != http.StatusNoContent || photos("ana") != 1 {
			t.Fatalf("tocó la ajena: %d %v", code, obj)
		}
	}
	if code, obj, _ := m.send("PUT", route, ana, `{"content_base64":"aGk="}`); code != http.StatusUnprocessableEntity {
		t.Fatalf("no es una imagen: %d %v", code, obj)
	}
	if code, obj, _ := m.send("DELETE", route, ana, ""); code != http.StatusNoContent || photos("ana") != 0 {
		t.Fatalf("quitar: %d %v", code, obj)
	}

	const profile = "/api/v1/user/profile"
	if code, obj, _ := m.send("PATCH", profile, bot, `{"hidden":true}`); code != http.StatusForbidden {
		t.Fatalf("el agente oculta: %d %v", code, obj)
	}
	if code, obj, _ := m.send("PATCH", profile, ana, `{"hidden":true}`); code != http.StatusOK || obj["hidden"] != true {
		t.Fatalf("ocultar: %d %v", code, obj)
	}
	if _, obj, _ := m.send("GET", profile, beto, ""); obj["hidden"] != false {
		t.Fatalf("Beto quedó oculto: %v", obj)
	}
	if code, obj, _ := m.send("GET", "/api/v1/users/ana", beto, ""); code != http.StatusNotFound {
		t.Fatalf("Beto ve el perfil oculto: %d %v", code, obj)
	}
}
