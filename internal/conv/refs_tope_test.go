package conv

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// sinReferencias es una base sin referencias automáticas.
type sinReferencias struct{ store.Querier }

func (sinReferencias) ListOrgAutolinksOfProject(context.Context, uuid.UUID) ([]store.ListOrgAutolinksOfProjectRow, error) {
	return nil, nil
}

func (sinReferencias) ListProjectAutolinks(context.Context, uuid.UUID) ([]store.ListProjectAutolinksRow, error) {
	return nil, nil
}

// Ataque: muchos comentarios llenos de `#N` distintos no son una consulta por cada uno.
func TestResolverTopaLasConsultas(t *testing.T) {
	s := New(nil, sinReferencias{})
	asked := 0
	s.Register(Kind{Name: "issue", Path: func(key string) string { return "/issues/" + key },
		Exists: func(context.Context, store.Querier, uuid.UUID, string) (bool, error) { asked++; return true, nil }})
	var texts []string
	n := 0
	for range 20 {
		var b strings.Builder
		for range 200 {
			n++
			b.WriteString("#" + strconv.Itoa(n) + " ")
		}
		texts = append(texts, b.String())
	}
	r := s.NewResolver(context.Background(), Project{ID: uuid.New(), OrgSlug: "o", Slug: "p"}, texts...)
	if asked != maxResolved {
		t.Fatalf("consultas: %d", asked)
	}
	if _, _, ok := r.Item("", 1); !ok {
		t.Fatal("la primera referencia debía resolverse")
	}
	if _, _, ok := r.Item("", uint64(n)); ok {
		t.Fatal("la que pasa del tope se queda como texto")
	}
}
