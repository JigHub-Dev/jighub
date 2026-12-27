package proposals

import (
	"context"
	"errors"
	"strings"

	"jighub/internal/issues"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/trunks"
)

// Imported es un pull request abierto de otro sitio, o una propuesta de la exportación de un proyecto, que entra como propuesta.
// Lo escribió alguien de fuera, sin cuenta aquí.
type Imported struct {
	Title string
	// Author es cómo lo nombra el origen («github:ana»). No es una cuenta de aquí ni se busca ninguna que se llame así.
	Author string
	BaseTx uint64
	Files  []FileInput
	// Patch es un diff unificado sobre BaseTx, en vez de Files.
	Patch string
	Draft bool
	// ByWriter: quien la trae puede ser quien la escribió en el origen, así que su visto bueno no vale como el de otra persona.
	ByWriter bool
}

// ErrImportedSecret es lo traído que el freno de claves del proyecto detiene: lo propuesto lo lee quien ve la propuesta.
var ErrImportedSecret = errors.New("el freno de claves del proyecto la detiene") // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)

// external dice si el autor es de fuera: el nombre de una cuenta de aquí no admite «:».
func external(handle string) bool { return strings.Contains(handle, ":") }

// mentionOf es cómo se nombra al autor en lo que se guarda en jig. A quien viene de fuera («github:ana») no se le pone «@»:
// en git, «@github» mencionaría a otra cuenta, aquí o en el destino del espejo.
func mentionOf(handle string) string {
	if external(handle) {
		return handle
	}
	return "@" + handle
}

// authorResolves es a quién le toca arreglar la propuesta: a quien la propuso; si es de fuera, a quien pueda escribir aquí.
func authorResolves(pr Proposal) saying {
	if external(pr.Author.Handle) {
		return says(textos.RevisionUnionQuienEscribe)
	}
	return lit("@" + pr.Author.Handle)
}

// Import abre la propuesta a nombre de Author. No avisa a nadie, no pide revisión, no emite eventos ni sube nada al tronco; correr
// sus pruebas pide que un miembro lo apruebe. after corre en la misma transacción con el número, para guardar lo demás: la
// propuesta entra entera o no entra. Quién puede traerla lo comprueba quien llama.
func (s *Service) Import(ctx context.Context, p store.Project, by store.User, in Imported, after func(ctx context.Context, q store.Querier, number int) error) (int, error) {
	if err := s.TakesNew(ctx, p); err != nil {
		return 0, err
	}
	input := Input{BaseTx: in.BaseTx, Files: in.Files, Patch: in.Patch, unbraked: true}
	ctx, release, err := reserve(ctx, inputSize(input))
	if err != nil {
		return 0, err
	}
	defer release()
	changes, base, err := s.Prepare(ctx, p, input)
	if err != nil {
		return 0, err
	}
	title := cleanTitle(in.Title)
	if r := []rune(title); len(r) > MaxTitle {
		title = strings.TrimSpace(string(r[:MaxTitle]))
	}
	if title == "" {
		title = in.Author
	}
	pay := payer{org: &p.OrgID}
	number := 0
	err = s.keep(ctx, pay, "", changes, func(ctx context.Context, q store.Querier) error {
		n, err := issues.NextNumber(ctx, q, p.ID)
		if err != nil {
			return err
		}
		number = int(n)
		row, err := q.InsertProposal(ctx, store.InsertProposalParams{
			ProjectID: p.ID, Number: int32(n), Title: title, Trunk: trunks.Principal, BaseTx: int64(base), AuthorKind: "user",
			AuthorName: in.Author, Draft: in.Draft,
		})
		if err != nil {
			return err
		}
		if in.ByWriter {
			if err := q.AddProposalContributors(ctx, store.AddProposalContributorsParams{ID: row.ID, Names: []string{"user:" + by.ID.String()}}); err != nil {
				return err
			}
		}
		if err := s.insertRevision(ctx, q, row, 1, base, in.Author, "Primera versión", changes, pay, true, true, revisionSource{}); err != nil { // idioma: no (se guarda con la versión)
			return err
		}
		return after(ctx, q, number)
	})
	return number, err
}
