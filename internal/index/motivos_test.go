package index

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/purgados"
	"jighub/internal/store"
)

// motivos es la propuesta 1 y su línea de tiempo; no hay ninguna otra.
type motivos struct {
	store.Querier
	title  string
	events []store.ConvEvent
	listed bool // la lista de lo eliminado tiene un título de la propuesta
}

func (m motivos) GetProposal(_ context.Context, p store.GetProposalParams) (store.Proposal, error) {
	if p.Number != 1 {
		return store.Proposal{}, pgx.ErrNoRows
	}
	return store.Proposal{Title: m.title}, nil
}

func (m motivos) HasPurgedProposalTitle(context.Context, string) (bool, error) { return m.listed, nil }

func (m motivos) ListEvents(context.Context, store.ListEventsParams) ([]store.ConvEvent, error) {
	return m.events, nil
}

// Al rehacer el índice, un título eliminado para siempre no vuelve desde el motivo que guarda jig.
func TestMotiveWithoutPurgedTitle(t *testing.T) {
	purged := motivos{title: "Nuevo", events: []store.ConvEvent{{Kind: "renamed", Data: []byte(`{"from":"Viejo","to":"Nuevo","to_purged":false,"from_purged":true}`)}}}
	clean := motivos{title: "Nuevo"}
	restored := motivos{title: "Anterior", listed: true}
	gone := " (propuesta #1, versión 2)"
	for _, c := range []struct {
		name   string
		q      motivos
		in     string
		expect string
	}{
		{"eliminado", purged, "@4 secreto [jh-ab12]" + gone, "@4 " + purgados.TitlePlaceholder + " [jh-ab12]" + gone},
		{"en una reversión", purged, "Revertido (@5: secreto" + gone + ")", "Revertido (@5: " + purgados.TitlePlaceholder + gone + ")"},
		{"el vigente", purged, "Nuevo" + gone, "Nuevo" + gone},
		{"uno que sigue en la historia", purged, "Viejo" + gone, "Viejo" + gone},
		{"la base es anterior al título", restored, "secreto" + gone, purgados.TitlePlaceholder + gone},
		{"la propuesta no está en la base", restored, "secreto (propuesta #2, versión 1)", purgados.TitlePlaceholder + " (propuesta #2, versión 1)"},
		{"nada eliminado", clean, "otro" + gone, "otro" + gone},
		{"otra propuesta", purged, "secreto (propuesta #2, versión 1)", "secreto (propuesta #2, versión 1)"},
		{"sin propuesta", purged, "arreglo del inicio", "arreglo del inicio"},
		{"reversión recortada en la marca", purged, "Revertido (@5: secreto (propu…", "Revertido (@5: " + purgados.TitlePlaceholder + " (propu…"},
		{"reversión recortada en el título", purged, "Revertido (@5: secr…", "Revertido (@5: " + purgados.TitlePlaceholder + "…"},
		{"reversión recortada de otra cosa", purged, "Revertido (@6: arreglo del ini…", "Revertido (@6: arreglo del ini…"},
	} {
		origin := func(tx uint64) (string, error) {
			if tx == 5 {
				return "secreto" + gone, nil
			}
			return "arreglo del inicio", nil
		}
		got, err := CleanMotive(context.Background(), c.q, uuid.New(), c.in, origin)
		if err != nil || got != c.expect {
			t.Errorf("%s: %q %v, se esperaba %q", c.name, got, err, c.expect)
		}
	}
}
