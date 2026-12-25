package web_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// Más avisos de los que caben en una tanda, todos más nuevos y ninguno para esta persona, no esconden el que sí es suyo.
func TestTelefonoLoAjenoNoTapaLoPropio(t *testing.T) {
	const many = 130
	ctx := context.Background()
	for name, c := range map[string]struct {
		own, others func(t *testing.T, e *env, user, open, closed uuid.UUID)
	}{
		"avisos de un proyecto que ya no lee": {
			own: func(t *testing.T, e *env, user, open, _ uuid.UUID) { phoneNotice(t, e, user, open, "el suyo") },
			others: func(t *testing.T, e *env, user, _, closed uuid.UUID) {
				for range many {
					phoneNotice(t, e, user, closed, "ajeno")
				}
			},
		},
		"avisos de una clase que pide más permiso": {
			own: func(t *testing.T, e *env, user, open, _ uuid.UUID) { phoneNotice(t, e, user, open, "el suyo") },
			others: func(t *testing.T, e *env, user, open, _ uuid.UUID) {
				for range many {
					phoneNotice(t, e, user, open, "ajeno")
				}
				if _, err := e.pl.Exec(ctx, `UPDATE notifications SET kind = 'analisis-grave', urgency = 'inmediata' WHERE title = 'ajeno'`); err != nil {
					t.Fatal(err)
				}
			},
		},
		"conversación": {
			own: func(t *testing.T, e *env, user, open, _ uuid.UUID) { phoneMention(t, e, user, open, "suyo") },
			others: func(t *testing.T, e *env, user, _, closed uuid.UUID) {
				for range many {
					phoneMention(t, e, user, closed, "ajeno")
				}
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			e, f := phoneEnv(t)
			open := phoneProject(t, e)
			closed, err := e.q.CreateProject(ctx, store.CreateProjectParams{OrgID: open.OrgID, Slug: "cerrado", Name: "Cerrado", JigdProject: "cerrado", Visibility: authz.VisPrivate})
			if err != nil {
				t.Fatal(err)
			}
			beto, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
			if err != nil {
				t.Fatal(err)
			}
			e.sessionFor(t, beto.ID) // no es miembro de la organización: solo lee lo público
			_, body := phoneBody(t, map[string][2]string{}, "de-beto", false)
			e.register(t, body, http.StatusNoContent)
			if _, err := e.pl.Exec(ctx, `UPDATE push_devices SET show_text = true`); err != nil {
				t.Fatal(err)
			}
			c.own(t, e, beto.ID, open.ID, closed.ID)
			c.others(t, e, beto.ID, open.ID, closed.ID)
			if n := e.flush(t); n != 1 || !strings.Contains(f.sent[0], "suyo") || strings.Contains(f.sent[0], "ajeno") {
				t.Fatalf("envíos: %d %v", n, f.sent)
			}
		})
	}
}

func phoneMention(t *testing.T, e *env, user, project uuid.UUID, from string) {
	t.Helper()
	if err := e.q.InsertNotice(context.Background(), store.InsertNoticeParams{RecipientUserID: &user, ProjectID: project, Kind: "mention",
		SubjectKind: "issue", SubjectKey: "1", FromName: from, Excerpt: "hola"}); err != nil {
		t.Fatal(err)
	}
}
