package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/community"
)

// Cada cuenta lee su propia situación (la de un agente es la de su responsable) y nadie la de otra.
func TestAPIMiSituacion(t *testing.T) {
	f := withAccounts(t)
	ctx := context.Background()
	com := community.New(f.pool, f.q)
	f.a.SetCommunity(api.CommunityTools{Com: com, Pool: f.pool})
	if _, err := com.Sanction(ctx, community.SanctionInput{ProjectID: f.pub.ID, By: f.ana, Target: f.beto, Level: community.StepWarn, Note: "zzaviso"}); err != nil {
		t.Fatal(err)
	}
	path := strings.TrimSuffix(wikiPub, "/wiki") + "/my-standing"
	read := func(token string) string {
		t.Helper()
		code, obj, _ := f.send("GET", path, token, "")
		if code != http.StatusOK {
			t.Fatalf("mi situación: %d %v", code, obj)
		}
		b, err := json.Marshal(obj)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	beto := read(f.token(t, f.beto, f.beto, authz.ProjectRead, authz.UserRead))
	for _, want := range []string{"zzaviso", `"state":"warning"`, `"can_appeal":true`} {
		if !strings.Contains(beto, want) {
			t.Errorf("falta %s: %s", want, beto)
		}
	}
	if ana := read(f.token(t, f.ana, f.ana, authz.ProjectRead, authz.UserRead)); strings.Contains(ana, "zzaviso") {
		t.Errorf("otra cuenta ve la sanción: %s", ana)
	}
	if code, obj, _ := f.send("GET", path, "", ""); code != http.StatusUnauthorized {
		t.Errorf("sin token: %d %v", code, obj)
	}
	if code, obj, _ := f.send("GET", path, f.token(t, f.beto, f.beto, authz.ProjectRead), ""); code != http.StatusForbidden {
		t.Errorf("sin user.read: %d %v", code, obj)
	}
}
