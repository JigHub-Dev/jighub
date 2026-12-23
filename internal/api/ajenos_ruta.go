package api

// Quién más está ahora en las rutas que alguien va a cambiar (`others` en `land-status?path=`): borradores sin entrar según
// jig, avisos de intención y propuestas abiertas, en una sola respuesta para no pisarse. Solo para miembros, como el
// enjambre. No reserva ni bloquea nada.

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"time"

	"jighub/internal/autoria"
	"jighub/internal/claves"
	"jighub/internal/issues"
	"jighub/internal/store"
)

const (
	maxOthers = 20
	// maxOtherPaths son las rutas en que se miran propuestas y avisos: cada una es una consulta.
	maxOtherPaths = 10
	maxOtherFiles = 10
)

const (
	otherDraft    = "draft"
	otherIntent   = "intent"
	otherProposal = "proposal"
)

type otherWorkJSON struct {
	Kind  string `json:"kind"` // draft | intent | proposal
	Agent string `json:"agent"`
	// Note es la tarea del borrador, la nota del aviso o el título de la propuesta.
	Note   string `json:"note,omitempty"`
	Number int    `json:"number,omitempty"`
	// Paths son las rutas de las preguntadas (o archivos dentro de ellas) que toca.
	Paths []string `json:"paths"`
	// NoSignal: jig lleva rato sin latido de esa carpeta.
	NoSignal bool `json:"no_signal,omitempty"`
}

type otherWork struct {
	list  []otherWorkJSON
	index map[string]int
}

// add junta lo de una misma cosa (mismo borrador, aviso o propuesta) en una entrada.
func (o *otherWork) add(key string, x otherWorkJSON, paths ...string) {
	i, seen := o.index[key]
	if !seen {
		if len(o.list) >= maxOthers {
			return
		}
		x.Paths = []string{}
		i = len(o.list)
		o.index[key] = i
		o.list = append(o.list, x)
	}
	for _, p := range paths {
		if len(o.list[i].Paths) < maxOtherFiles && !slices.Contains(o.list[i].Paths, p) {
			o.list[i].Paths = append(o.list[i].Paths, p)
		}
	}
}

// othersOn mira quién más está en paths, sin contar lo de mine (agentes y cuentas de quien pregunta). unread nombra lo que
// no se pudo leer: ahí un vacío no quiere decir que no haya nadie.
func (a *API) othersOn(ctx context.Context, p store.Project, paths, mine []string) (out []otherWorkJSON, unread []string) {
	own := func(name string) bool {
		return slices.ContainsFunc(mine, func(x string) bool { return x != "" && strings.EqualFold(x, name) })
	}
	failed := func(part string, err error) {
		slog.WarnContext(ctx, "api: quién más está en unas rutas", "parte", part, "proyecto", p.Slug, "error", err)
		if !slices.Contains(unread, part) {
			unread = append(unread, part)
		}
	}
	found := otherWork{index: map[string]int{}}
	if a.t.JD != nil && p.JigdUnlinkedName == nil {
		folders, err := a.t.JD.Folders(ctx, p.JigdProject)
		if err != nil {
			failed("drafts", err)
		}
		for _, path := range paths {
			for _, b := range autoria.InProgress(folders.Folders, path) {
				if !own(b.Agent) {
					task := claves.Redact(b.Task)
					found.add(otherDraft+"\x00"+b.Agent+"\x00"+task, otherWorkJSON{Kind: otherDraft, Agent: b.Agent, Note: firstRunes(task, maxEntryMotive), NoSignal: b.NoSignal}, b.Files...)
				}
			}
		}
	}
	for _, path := range paths[:min(len(paths), maxOtherPaths)] {
		if a.t.SearchDB != nil {
			intents, err := autoria.IntentsOn(ctx, a.t.SearchDB, p.ID, time.Now(), path)
			if err != nil {
				failed("intents", err)
			}
			for _, i := range intents {
				if !own(i.Agent) {
					found.add(otherIntent+"\x00"+i.Agent+"\x00"+i.Path, otherWorkJSON{Kind: otherIntent, Agent: i.Agent, Note: claves.Redact(i.Note)}, i.Path)
				}
			}
		}
		if a.prop.Props != nil {
			list, _, err := a.prop.Props.OpenOnPath(ctx, p, path, maxPathProposals)
			if err != nil {
				failed("proposals", err)
			}
			for _, x := range list {
				if !own(x.Author.Handle) {
					title, _ := issues.VisibleLine(x.Title)
					found.add(otherProposal+"\x00"+x.ID.String(), otherWorkJSON{Kind: otherProposal, Agent: x.Author.Handle, Note: title, Number: x.Number}, path)
				}
			}
		}
	}
	return found.list, unread
}
