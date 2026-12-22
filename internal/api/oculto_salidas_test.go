package api_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// La API entrega el texto tal cual; allí donde otra persona puede haber escondido algo, lo dice.
func TestHiddenTextFlagOnOtherOutputs(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	f.withIssues()
	ctx := context.Background()
	base := "/api/v1/projects/acme/abierto"
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	for _, title := range []string{"Epica", "Pieza\u202e", "Limpia"} {
		if code, obj, _ := f.send("POST", base+"/issues", maint, `{"title":"`+title+`"}`); code != 201 {
			t.Fatalf("crear %q: %d %v", title, code, obj)
		}
	}
	code, obj, _ := f.send("PATCH", base+"/issues/1", maint, `{"sub_issues":[2,3]}`)
	subs, _ := obj["sub_issues"].([]any)
	if code != 200 || len(subs) != 2 {
		t.Fatalf("sub_issues: %d %v", code, obj)
	}
	for _, x := range subs {
		m := x.(map[string]any)
		if (m["hidden_text"] == true) != (m["number"].(float64) == 2) {
			t.Errorf("sub-issue: %v", m)
		}
	}
	if _, err := f.q.InsertNotification(ctx, store.InsertNotificationParams{UserID: f.beto.ID, ProjectID: &f.pub.ID, Kind: "aprobacion", Urgency: "inmediata",
		Subject: "s", Title: "aviso\U000E0053", Href: "/acme/abierto/aprobaciones", Detail: []byte("{}")}); err != nil {
		t.Fatal(err)
	}
	_, _, arr := f.send("GET", "/api/v1/user/notifications", f.token(t, f.beto, f.beto, authz.UserRead), "")
	found := false
	for _, x := range arr {
		m := x.(map[string]any)
		found = found || m["title"] == "aviso\U000E0053" && m["hidden_text"] == true
	}
	if !found {
		t.Errorf("aviso sin marca: %v", arr)
	}
	f.hubEvent(t, f.pub, "land", "motivo\u200b")
	f.hubEvent(t, f.pub, "land", "normal")
	_, _, arr = f.send("GET", eventsPath, "", "")
	marked := map[string]bool{}
	for _, x := range arr {
		m := x.(map[string]any)
		marked[m["title"].(string)] = m["hidden_text"] == true
	}
	if !marked["motivo\u200b"] || marked["normal"] {
		t.Errorf("eventos: %v", marked)
	}
}
