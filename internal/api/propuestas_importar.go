package api

// Traer una propuesta de la exportación de un proyecto, abierta, ya unida o cerrada: POST …/proposals/import (`jh org importar`). El archivo es de
// fuera y no se confía: el autor queda como texto «zip:…», sin cuenta aunque se llame como una de aquí; las reseñas del origen
// entran como comentarios; el visto bueno de quien la trae no vale como el de otra persona, y no se avisa a nadie.

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/escritura"
	"jighub/internal/issues"
	"jighub/internal/md"
	"jighub/internal/proposals"
	"jighub/internal/reglaclaves"
	"jighub/internal/store"
)

const (
	propImportMax         = 16 << 20 // el cuerpo entero
	propImportComments    = 500
	propImportTextMax     = 64 << 10
	propImportAuthorRunes = 60
)

type propImportCommentIn struct {
	Author    string    `json:"author"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
}

type propImportIn struct {
	// Origin es el proyecto del que salió («org/proyecto») y Number su número allí: repetir no la duplica.
	Origin    string                `json:"origin"`
	Number    int                   `json:"number"`
	Title     string                `json:"title"`
	Author    string                `json:"author"`
	Body      string                `json:"body"`
	BaseTx    uint64                `json:"base_tx"`
	Patch     string                `json:"patch"`
	Draft     bool                  `json:"draft"`
	CreatedAt time.Time             `json:"created_at"`
	Comments  []propImportCommentIn `json:"comments"`
	// State es cómo quedó allí: vacío u «open», «merged» (con MergedTx, el @N de aquí en que entró su código) o «closed».
	// By es quién la unió o la cerró; queda como texto.
	State    string `json:"state,omitempty"`
	MergedTx uint64 `json:"merged_tx,omitempty"`
	By       string `json:"by,omitempty"`
}

type propImportJSON struct {
	Number   int  `json:"number"`
	Existing bool `json:"existing"` // ya se había traído: no se toca
}

var reImportOrigin = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}/[a-z0-9][a-z0-9._-]{0,99}$`)

// importedAuthor es el nombre que se guarda de alguien de fuera. Siempre lleva «:», que ninguna cuenta de aquí puede tener.
func importedAuthor(name string) string {
	clean := strings.Map(func(r rune) rune {
		if r == '.' || r == '_' || r == '-' || (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			return r
		}
		return '-'
	}, strings.TrimPrefix(strings.TrimSpace(name), "@"))
	if len(clean) > propImportAuthorRunes {
		clean = clean[:propImportAuthorRunes]
	}
	if clean == "" {
		clean = "desconocido" // idioma: no (se guarda como nombre)
	}
	return "zip:" + clean
}

func (a *API) propImport(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	// Traer lo de otros es de quien administra el destino, y además tiene que poder proponer.
	for _, act := range []authz.Action{authz.ProjectSettings, authz.ProjectPropose} {
		if !a.can(r.Context(), c, act, p) {
			a.deny(w, r, c, act, "project", p.ID.String())
			return
		}
	}
	if err := a.prop.Props.TakesNew(r.Context(), p); err != nil {
		a.failProp(w, err)
		return
	}
	if _, good = a.gateWrite(w, r, c, p, community.ActPropose); !good {
		return
	}
	done, good := uploading(w, c)
	if !good {
		return
	}
	defer done()
	u, err := a.d.Q.GetUser(r.Context(), c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	var counted proposals.Input // antes de leer el cuerpo: la petición cuenta aunque luego no sirva
	if err := a.prop.Props.Admit(r.Context(), p, u, &counted); err != nil {
		a.failProp(w, err)
		return
	}
	r, release, good := a.reserveBody(w, r)
	if !good {
		return
	}
	defer release()
	var in propImportIn
	if !readBody(w, r, &in, bodyRules{max: propImportMax}) {
		return
	}
	if c, p, good = a.stillMay(w, r, c, p, authz.ProjectSettings); !good { // recibir pudo tardar
		return
	}
	if !a.can(r.Context(), c, authz.ProjectPropose, p) {
		a.deny(w, r, c, authz.ProjectPropose, "project", p.ID.String())
		return
	}
	if !reImportOrigin.MatchString(in.Origin) || in.Number < 1 || in.Number > 1<<30 || in.BaseTx == 0 || strings.TrimSpace(in.Patch) == "" || strings.TrimSpace(in.Title) == "" {
		fail(w, http.StatusUnprocessableEntity, "invalid", "Hacen falta origin (org/proyecto), number, title, base_tx y patch.")
		return
	}
	if len(in.Comments) > propImportComments || len(in.Body) > propImportTextMax || !utf8.ValidString(in.Patch) {
		fail(w, http.StatusUnprocessableEntity, "invalid", "La propuesta trae demasiado para importarla.")
		return
	}
	for _, x := range in.Comments {
		if len(x.Body) > propImportTextMax {
			fail(w, http.StatusUnprocessableEntity, "invalid", "La propuesta trae demasiado para importarla.")
			return
		}
	}
	ctx := r.Context()
	switch in.State {
	case "", "open", "closed":
	case "merged":
		if in.MergedTx == 0 || in.MergedTx > 1<<62 || !a.landExists(ctx, p, in.MergedTx) {
			fail(w, http.StatusUnprocessableEntity, "invalid", "Una unida pide merged_tx, un @N de este proyecto.")
			return
		}
	default:
		fail(w, http.StatusUnprocessableEntity, "invalid", "state es open, merged o closed.")
		return
	}
	source := "zip:" + in.Origin
	was := store.GetPullImportParams{ProjectID: p.ID, Source: source, SourceNumber: int32(in.Number)}
	switch prior, err := a.d.Q.GetPullImport(ctx, was); {
	case err == nil && prior.Proposal != nil:
		ok(w, propImportJSON{Number: int(*prior.Proposal), Existing: true})
		return
	case err != nil && !errors.Is(err, pgx.ErrNoRows):
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo mirar si ya estaba.")
		return
	}
	patch := strings.ReplaceAll(in.Patch, "\r\n", "\n")
	// Lo propuesto se guarda y lo lee quien ve la propuesta: una clave se detiene igual que al proponer a mano.
	rule := reglaclaves.For(ctx, a.t.JD, p.JigdProject).Since(escritura.Before(ctx, a.t.JD, p.JigdProject, in.BaseTx))
	if no := escritura.ProposalSecrets(rule, nil, patch, nil); no != nil {
		failDetails(w, no.Status, no.Code, no.Msg, commitProblems{BaseTx: in.BaseTx, Paths: no.Paths, Problems: no.Problems})
		return
	}
	// El texto de fuera no menciona ni referencia nada de aquí.
	now := time.Now()
	when := func(t time.Time) pgtype.Timestamptz {
		if t.IsZero() || t.After(now) {
			t = now
		}
		return pgtype.Timestamptz{Time: t, Valid: true}
	}
	body, err := md.Neutralize(ctx, in.Body)
	if err != nil {
		a.failProp(w, err)
		return
	}
	texts := make([]string, len(in.Comments))
	for i, x := range in.Comments {
		if texts[i], err = md.Neutralize(ctx, x.Body); err != nil {
			a.failProp(w, err)
			return
		}
	}
	author := importedAuthor(in.Author)
	number, err := a.prop.Props.Import(ctx, p, u, proposals.Imported{
		Title: in.Title, Author: author, BaseTx: in.BaseTx, Patch: patch, Draft: in.Draft && (in.State == "" || in.State == "open"),
		ByWriter: true, // del archivo no se puede saber quién la escribió: el visto bueno de quien la trae no cuenta como el de otra persona
	}, func(ctx context.Context, q store.Querier, n int) error {
		sub := proposals.Subject(cp, n)
		d, err := q.EnsureDescription(ctx, store.EnsureDescriptionParams{ProjectID: p.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
		if err != nil {
			return err
		}
		if err := q.SetImportedDescription(ctx, store.SetImportedDescriptionParams{ID: d.ID, Body: issues.TrimBody(body), AuthorName: author, CreatedAt: when(in.CreatedAt)}); err != nil {
			return err
		}
		for i, x := range in.Comments {
			if strings.TrimSpace(texts[i]) == "" {
				continue
			}
			if _, err := q.InsertImportedConvComment(ctx, store.InsertImportedConvCommentParams{ProjectID: p.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key,
				AuthorName: importedAuthor(x.Author), Body: issues.TrimBody(texts[i]), CreatedAt: when(x.CreatedAt)}); err != nil {
				return err
			}
		}
		// Unida o cerrada allí: se apunta así en la misma transacción. No entra código ni cuenta ningún visto bueno.
		by := importedAuthor(in.By)
		switch in.State {
		case "merged":
			at := int64(in.MergedTx)
			if _, err := q.MergeProposal(ctx, store.MergeProposalParams{ProjectID: p.ID, Number: int32(n), MergedTx: &at, MergedByName: &by}); err != nil {
				return err
			}
		case "closed":
			why := "manual"
			if _, err := q.CloseProposal(ctx, store.CloseProposalParams{ProjectID: p.ID, Number: int32(n), ClosedBy: &by, CloseReason: &why}); err != nil {
				return err
			}
		}
		// Si otra petición la trajo entretanto, la clave repetida deshace también esta propuesta.
		return q.InsertOpenPullImport(ctx, store.InsertOpenPullImportParams{ProjectID: p.ID, Source: source, SourceNumber: int32(in.Number),
			Proposal: int32(n), Title: string([]rune(strings.TrimSpace(in.Title))[:min(utf8.RuneCountInString(strings.TrimSpace(in.Title)), 300)]), SourceUpdatedAt: when(in.CreatedAt), ImportedBy: u.Handle})
	})
	if err != nil {
		a.failSuggestion(w, err)
		return
	}
	a.au.Log(context.WithoutCancel(ctx), audit.Event{OrgID: &org.ID, Action: "project.proposal.import", ResourceKind: "project", ResourceID: p.ID.String(),
		IP: c.ip, Detail: map[string]any{"propuesta": number, "origen": in.Origin, "permiso": string(authz.ProjectSettings)}}.By(c.actor))
	created(w, propImportJSON{Number: number})
}
