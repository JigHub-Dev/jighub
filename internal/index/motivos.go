package index

// Los motivos antiguos, de cuando jighub escribía el título de la propuesta en ellos, siguen en jig, que no se puede
// reescribir: al rehacer el índice traerían de vuelta un título eliminado para siempre.

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/purgados"
	"jighub/internal/store"
)

var (
	// titledMotive: lo que va delante, el título, y la marca con «(propuesta #n».
	titledMotive = regexp.MustCompile(`^((?:@[0-9]+ )?)(.*?)( (?:\[jh-[0-9a-f]+\])? *\(propuesta #([0-9]{1,9})(?: de @|, versión ))`)
	// revertedIn: en el motivo de una reversión, donde empieza el del @N revertido.
	revertedIn = regexp.MustCompile(`\(@([0-9]+): `)
)

// CleanMotive quita de motive el título de una propuesta que ya no la tiene ni la tuvo sin haberse eliminado. origin da el
// motivo que jig guarda de un @N: lo pide la reversión recortada, que ya no lleva la marca «(propuesta #n».
func CleanMotive(ctx context.Context, q store.Querier, project uuid.UUID, motive string, origin func(tx uint64) (string, error)) (string, error) {
	start := 0
	at := revertedIn.FindStringSubmatchIndex(motive)
	if at != nil {
		start = at[1]
	}
	m := titledMotive.FindStringSubmatchIndex(motive[start:])
	if m == nil {
		if head, cut := strings.CutSuffix(motive[start:], "…"); at != nil && cut {
			return cleanCutRevert(ctx, q, project, motive, head, start, motive[at[2]:at[3]], origin)
		}
		return motive, nil
	}
	from, to := start+m[4], start+m[5]
	title := motive[from:to]
	switch title {
	case "Unir", "Copia de prueba", purgados.TitlePlaceholder: // los de ahora no llevan título; idioma: no: dato que se compara
		return motive, nil
	}
	n := motive[start+m[8] : start+m[9]]
	number, err := strconv.ParseInt(n, 10, 32)
	if err != nil {
		return motive, nil
	}
	p, err := q.GetProposal(ctx, store.GetProposalParams{ProjectID: project, Number: int32(number)})
	missing := errors.Is(err, pgx.ErrNoRows)
	if err != nil && !missing {
		return "", err
	}
	if !missing && title == p.Title {
		return motive, nil
	}
	var events []store.ConvEvent
	if !missing {
		if events, err = q.ListEvents(ctx, store.ListEventsParams{ProjectID: project, SubjectKind: "proposal", SubjectKey: n}); err != nil {
			return "", err
		}
	}
	purged := !missing && p.Title == purgados.TitlePlaceholder
	for _, e := range events {
		if e.Kind != "renamed" {
			continue
		}
		var data struct {
			From, To   string
			FromPurged bool `json:"from_purged"`
			ToPurged   bool `json:"to_purged"`
		}
		if err := json.Unmarshal(e.Data, &data); err != nil {
			return "", err
		}
		if title == data.From || title == data.To {
			return motive, nil
		}
		purged = purged || data.FromPurged || data.ToPurged
	}
	if !purged {
		// Una base anterior (restaurada) puede no conocer el título ni la propuesta: basta que la lista de lo eliminado diga que
		// a ese número se le eliminó alguno.
		if purged, err = q.HasPurgedProposalTitle(ctx, project.String()+":"+strconv.FormatInt(number, 10)); err != nil {
			return "", err
		}
	}
	if !purged {
		return motive, nil
	}
	return motive[:from] + purgados.TitlePlaceholder + motive[to:], nil
}

// cleanCutRevert es CleanMotive para una reversión de @num cuyo motivo, desde start, es head: un principio recortado del de @num.
// Si a aquel se le quita el título, se quita también de head lo que quede de él.
func cleanCutRevert(ctx context.Context, q store.Querier, project uuid.UUID, motive, head string, start int, num string,
	origin func(tx uint64) (string, error)) (string, error) {
	tx, err := strconv.ParseUint(num, 10, 64)
	if err != nil || head == "" {
		return motive, nil
	}
	whole, err := origin(tx)
	if err != nil {
		return "", err
	}
	m := titledMotive.FindStringSubmatchIndex(whole)
	if m == nil || !strings.HasPrefix(whole, head) || len(head) <= m[4] {
		return motive, nil
	}
	clean, err := CleanMotive(ctx, q, project, whole, origin)
	if err != nil || clean == whole {
		return motive, err
	}
	return motive[:start] + head[:m[4]] + purgados.TitlePlaceholder + head[min(len(head), m[5]):] + "…", nil
}
