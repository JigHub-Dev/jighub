package issues_test

import (
	"context"
	"testing"
)

// El disparador de la cola busca el issue de una descripción por su número: la marca como cambiada solo si la clave es ese
// número tal cual, y una clave que no es un número no rompe la escritura.
func TestQueueDescriptionChangeFindsItsIssue(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.queued(t, 1)
	write := func(key, body string) {
		t.Helper()
		_, err := e.pool.Exec(ctx, `INSERT INTO conv_comments (project_id, subject_kind, subject_key, role, author_kind, author_name, body)
			VALUES ($1, 'issue', $2, 'description', 'system', '', $3)
			ON CONFLICT (project_id, subject_kind, subject_key) WHERE role = 'description' DO UPDATE SET body = EXCLUDED.body`, e.proj.ID, key, body)
		if err != nil {
			t.Fatalf("clave %q: %v", key, err)
		}
	}
	for _, key := range []string{"", "abc", "1a", "-1", "01", " 1", "2", "9999999999", "99999999999999999999"} {
		write(key, "otro")
		write(key, "y otro más")
	}
	if got := e.queueItem(t, 1); got.Changed {
		t.Fatalf("la marcó una clave que no es la suya: %+v", got)
	}
	write("1", "haz otra cosa")
	if got := e.queueItem(t, 1); !got.Changed {
		t.Fatalf("su descripción cambió y sigue como aprobada: %+v", got)
	}
}
