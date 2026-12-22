package conv

import (
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/store"
)

// Quién lee el texto de un comentario: anónimo, tercero, autor y quien modera, frente a borrado, oculto, ambos y pendiente.
func TestReadsText(t *testing.T) {
	author, other := uuid.New(), uuid.New()
	viewers := []struct {
		name string
		v    Viewer
	}{
		{"anónimo", Viewer{}},
		{"tercero", Viewer{UserID: &other}},
		{"autor", Viewer{UserID: &author}},
		{"modera", Viewer{UserID: &other, Moderator: true}},
	}
	gone := pgtype.Timestamptz{Valid: true}
	for _, c := range []struct {
		name    string
		comment store.ConvComment
		hidden  bool
		want    [4]bool
	}{
		{"a la vista", store.ConvComment{AuthorID: &author}, false, [4]bool{true, true, true, true}},
		{"borrado", store.ConvComment{AuthorID: &author, DeletedAt: gone}, false, [4]bool{false, false, true, true}},
		{"oculto", store.ConvComment{AuthorID: &author}, true, [4]bool{false, false, false, true}},
		{"borrado y oculto", store.ConvComment{AuthorID: &author, DeletedAt: gone}, true, [4]bool{false, false, false, true}},
		{"pendiente", store.ConvComment{AuthorID: &author, PendingBy: &author}, false, [4]bool{false, false, true, false}},
		{"borrado sin cuenta", store.ConvComment{DeletedAt: gone}, false, [4]bool{false, false, false, true}},
	} {
		for i, v := range viewers {
			if got := ReadsText(c.comment, c.hidden, v.v); got != c.want[i] {
				t.Errorf("%s, %s: %v, se esperaba %v", c.name, v.name, got, c.want[i])
			}
		}
	}
}

// Quién lee las versiones anteriores: quien lo escribió y quienes tienen un rol; en lo borrado u oculto manda ReadsText.
func TestReadsVersions(t *testing.T) {
	author, other := uuid.New(), uuid.New()
	viewers := []struct {
		name string
		v    Viewer
	}{
		{"anónimo", Viewer{}},
		{"tercero sin rol", Viewer{UserID: &other}},
		{"con rol", Viewer{UserID: &other, HasRole: true}},
		{"autor", Viewer{UserID: &author}},
		{"modera", Viewer{UserID: &other, Moderator: true}},
	}
	gone := pgtype.Timestamptz{Valid: true}
	for _, c := range []struct {
		name    string
		comment store.ConvComment
		hidden  bool
		want    [5]bool
	}{
		{"editado", store.ConvComment{AuthorID: &author, EditedAt: gone}, false, [5]bool{false, false, true, true, true}},
		{"borrado", store.ConvComment{AuthorID: &author, DeletedAt: gone}, false, [5]bool{false, false, false, true, true}},
		{"oculto", store.ConvComment{AuthorID: &author, EditedAt: gone}, true, [5]bool{false, false, false, false, true}},
	} {
		for i, v := range viewers {
			if got := ReadsVersions(c.comment, c.hidden, v.v, &author); got != c.want[i] {
				t.Errorf("%s, %s: %v, se esperaba %v", c.name, v.name, got, c.want[i])
			}
		}
	}
}
