package api_test

import (
	"context"
	"net/http"
	"slices"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Lo mío desde el cursor: de lo más viejo a lo más nuevo, sin repetir; marcar no lo hace volver, lo nuevo sí; lo recién escrito
// espera y lo de un proyecto que ya no se lee no sale.
func TestAPIMisEventos(t *testing.T) {
	f := setup(t)
	f.a.SetTools(api.Tools{MentionText: func(n store.ListNoticesForUserRow) (string, string) {
		return n.FromName + " te mencionó", "/" + n.OrgSlug + "/" + n.ProjectSlug
	}})
	ctx := context.Background()
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.priv.ID, UserID: &f.beto.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	notice := func(title, age string) {
		exec(`INSERT INTO notifications (user_id, kind, urgency, subject, title, updated_at) VALUES ($1, 'sancion', 'inmediata', $2, $2, now() - $3::interval)`, f.beto.ID, title, age)
	}
	notice("uno", "3 hours")
	exec(`INSERT INTO conv_notices (recipient_user_id, project_id, kind, subject_kind, subject_key, from_name, excerpt, created_at)
		VALUES ($1, $2, 'mention', 'land', '1', 'ana', 'x', now() - interval '2 hours')`, f.beto.ID, f.priv.ID)
	notice("tres", "1 hour")
	notice("recién", "0 seconds")

	mine := f.token(t, f.beto, f.beto, authz.UserRead, authz.UserNotifications)
	read := func(query string) ([]string, string) {
		t.Helper()
		code, obj, arr := f.send("GET", "/api/v1/user/events"+query, mine, "")
		if code != http.StatusOK {
			t.Fatalf("%s: %d %v", query, code, obj)
		}
		titles := []string{}
		for _, x := range arr {
			titles = append(titles, x.(map[string]any)["title"].(string))
		}
		next, _ := obj["next_cursor"].(string)
		if next == "" {
			t.Fatalf("%s: falta el cursor: %v", query, obj)
		}
		return titles, next
	}

	got, cursor := read("?limit=2")
	if !slices.Equal(got, []string{"uno", "ana te mencionó"}) {
		t.Fatalf("primera página: %v", got)
	}
	got, cursor = read("?limit=2&cursor=" + cursor)
	if !slices.Equal(got, []string{"tres"}) {
		t.Fatalf("segunda: %v", got)
	}
	exec(`UPDATE notifications SET state = 'hecha', done_at = now() WHERE user_id = $1`, f.beto.ID)
	if got, same := read("?cursor=" + cursor); len(got) != 0 || same != cursor {
		t.Fatalf("marcar no lo hace volver: %v %s %s", got, cursor, same)
	}
	exec(`UPDATE notifications SET updated_at = now() - interval '1 minute' WHERE title = 'uno'`)
	if got, _ := read("?cursor=" + cursor); !slices.Equal(got, []string{"uno"}) {
		t.Fatalf("lo que suma algo nuevo sale otra vez: %v", got)
	}

	if got, now := read("?start=now"); len(got) != 0 {
		t.Fatalf("desde ahora: %v %s", got, now)
	}
	exec("DELETE FROM project_roles WHERE project_id = $1 AND user_id = $2", f.priv.ID, f.beto.ID)
	if got, _ := read(""); slices.Contains(got, "ana te mencionó") {
		t.Fatalf("lo de un proyecto que ya no lee no sale: %v", got)
	}
	if code, obj, _ := f.send("GET", "/api/v1/user/events?cursor=eA", mine, ""); code != http.StatusBadRequest {
		t.Fatalf("cursor roto: %d %v", code, obj)
	}
}
