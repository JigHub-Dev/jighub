package api

// GET …/path-authors: quién está en un archivo o una carpeta antes de tocarla, y a quién preguntar por ella (internal/autoria,
// docs/diseno/QUIEN-ESTA-EN-UNA-RUTA.md y QUIEN-HA-TRABAJADO.md). Los avisos de intención se ponen en intenciones.go.

import (
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"jighub/internal/autoria"
	"jighub/internal/claves"
	"jighub/internal/issues"
	"jighub/internal/mensaje"
)

// maxPathProposals son las propuestas que se nombran en una ruta.
const maxPathProposals = 10

type pathAuthorJSON struct {
	Agent   string    `json:"agent"`
	Person  string    `json:"person,omitempty"`
	Changes int       `json:"changes"`
	LastTx  uint64    `json:"last_tx"`
	LastAt  time.Time `json:"last_at"`
}

type pathAuthorsJSON struct {
	Path    string           `json:"path"`
	Tx      uint64           `json:"tx"`
	Authors []pathAuthorJSON `json:"authors"`
	Looked  int64            `json:"looked"` // cambios mirados, los más nuevos
	// InProgress: quién la está cambiando sin haber entrado todavía. Solo para miembros.
	InProgress []busyPathJSON `json:"in_progress,omitempty"`
	// Unlisted: agentes con un borrador que jig no lista entero; no se sabe si la tocan. Solo para miembros.
	Unlisted []string `json:"in_progress_unlisted,omitempty"`
	// Intents: quién avisó que va a tocarla y aún no venció. Solo para miembros.
	Intents []pathIntentJSON `json:"intents,omitempty"`
	// Notes: lo que agentes y personas dejaron para quien trabaje ahí, como en el encargo de la cola; MoreNotes, las que no
	// caben. Solo para miembros.
	Notes     []swarmNoteJSON `json:"notes,omitempty"`
	MoreNotes int             `json:"more_notes,omitempty"`
	// Recent: lo último que entró en principal tocándola.
	Recent []pathChangeJSON `json:"recent"`
	// Proposals: propuestas abiertas cuya versión actual la toca; ProposalsTotal, cuántas hay.
	Proposals      []pathProposalJSON `json:"proposals"`
	ProposalsTotal int                `json:"proposals_total"`
	// Limited: quien pregunta no es miembro, así que no van ni el trabajo sin entrar ni los avisos.
	Limited bool `json:"limited,omitempty"`
	// Incomplete: lo que no se pudo leer (recent, proposals, in_progress, intents, notes). Vacío ahí no quiere decir que no haya.
	Incomplete []string `json:"incomplete,omitempty"`
}

type pathChangeJSON struct {
	Tx         uint64    `json:"tx"`
	Kind       string    `json:"kind"` // land | revert
	Agent      string    `json:"agent"`
	Motive     string    `json:"motive"`
	LandedAt   time.Time `json:"landed_at"`
	signedJSON           // en lo unido desde una propuesta (firma.go)
}

type pathProposalJSON struct {
	Number    int       `json:"number"`
	Title     string    `json:"title"`
	Author    string    `json:"author"`
	Draft     bool      `json:"draft,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
	URL       string    `json:"url"`
}

type busyPathJSON struct {
	Agent  string   `json:"agent"`
	Task   string   `json:"task,omitempty"`
	BaseTx uint64   `json:"base_tx"`
	Files  []string `json:"files"` // hasta 10; total dice cuántos de la ruta lleva
	Total  int      `json:"total"`
	// NoSignal: jig lleva rato sin latido de esa carpeta.
	NoSignal bool `json:"no_signal,omitempty"`
}

func (a *API) pathAuthors(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	rel, valid := cleanPath(r.URL.Query().Get("path"))
	if !valid || rel == "" {
		fail(w, http.StatusBadRequest, "invalid_request", "Falta path: un archivo o una carpeta.")
		return
	}
	if a.t.SearchDB == nil || a.t.JD == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta función no está disponible.")
		return
	}
	tip, good := a.pathIndexReady(w, r.Context(), p)
	if !good {
		return
	}
	found, err := autoria.PathAuthors(r.Context(), a.t.SearchDB, p.ID, rel, int64(tip))
	if err != nil {
		slog.ErrorContext(r.Context(), "api: quién ha trabajado en una ruta", "proyecto", p.Slug, "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el tronco.")
		return
	}
	out := pathAuthorsJSON{Path: rel, Tx: tip, Authors: []pathAuthorJSON{}, Recent: []pathChangeJSON{}, Proposals: []pathProposalJSON{}}
	failed := func(part string, err error) {
		slog.WarnContext(r.Context(), "api: quién está en una ruta", "parte", part, "proyecto", p.Slug, "error", err)
		out.Incomplete = append(out.Incomplete, part)
	}
	for _, x := range found {
		out.Looked = x.Looked
		out.Authors = append(out.Authors, pathAuthorJSON{Agent: x.Agent, Person: x.Human, Changes: x.Changes, LastTx: uint64(x.LastTx), LastAt: x.LastAt.UTC()})
	}
	recent, err := autoria.RecentChanges(r.Context(), a.t.SearchDB, p.ID, rel, int64(tip))
	if err != nil {
		failed("recent", err)
	}
	for _, x := range recent {
		out.Recent = append(out.Recent, pathChangeJSON{Tx: uint64(x.Tx), Kind: x.Kind, Agent: x.Agent, Motive: firstRunes(claves.Redact(mensaje.Titulo(x.Motive)), maxEntryMotive), LandedAt: x.LandedAt.UTC()})
	}
	signRows(r.Context(), a, p.ID, out.Recent, func(c *pathChangeJSON) shown { return shown{c.Tx, &c.Agent, &c.Motive, &c.signedJSON} })
	if a.prop.Props != nil {
		list, total, err := a.prop.Props.OpenOnPath(r.Context(), p, rel, maxPathProposals)
		if err != nil {
			failed("proposals", err)
		}
		out.ProposalsTotal = total
		for _, x := range list {
			title, _ := issues.VisibleLine(x.Title)
			out.Proposals = append(out.Proposals, pathProposalJSON{Number: x.Number, Title: title, Author: x.Author.Handle, Draft: x.Draft,
				UpdatedAt: x.UpdatedAt, URL: a.base(org, p) + "/propuestas/" + strconv.Itoa(x.Number)})
		}
	}
	if !a.member(r.Context(), c, p) { // como el enjambre: el trabajo sin terminar y los avisos son de los miembros
		out.Limited = true
		ok(w, out)
		return
	}
	folders, err := a.t.JD.Folders(r.Context(), p.JigdProject)
	if err != nil {
		failed("in_progress", err)
	}
	for _, b := range autoria.InProgress(folders.Folders, rel) {
		out.InProgress = append(out.InProgress, busyPathJSON{Agent: b.Agent, Task: claves.Redact(b.Task), BaseTx: b.BaseTx, Files: b.Files, Total: b.Total, NoSignal: b.NoSignal})
	}
	out.Unlisted = autoria.Unlisted(folders.Folders, rel)
	intents, err := autoria.IntentsOn(r.Context(), a.t.SearchDB, p.ID, time.Now(), rel)
	if err != nil {
		failed("intents", err)
	}
	for _, i := range intents {
		out.Intents = append(out.Intents, intentView(i))
	}
	if out.Notes, out.MoreNotes, err = a.pathNotes(r.Context(), cp, rel); err != nil {
		failed("notes", err)
	}
	ok(w, out)
}
