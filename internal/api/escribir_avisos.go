package api

// Lo que la respuesta de una escritura sin carpeta de jig (POST …/commits, …/restore y …/move) trae sobre las rutas que tocó:
// las notas del enjambre que vienen al caso, los avisos vivos de quien dijo que iba a tocarlas y si el tronco está en rojo. Es texto de otros y solo va a
// miembros cuyo token lee el proyecto. No frena ni hace fallar la escritura, que ya está hecha cuando se mira.

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"jighub/internal/authz"
	"jighub/internal/autoria"
	"jighub/internal/conv"
	"jighub/internal/store"
)

// writeNoticesWait es lo más que la respuesta de una escritura espera por las notas y los avisos.
const writeNoticesWait = 2 * time.Second

// writeNotices añade a out las notas y los avisos de las rutas de files. Lo que no se pueda leer lo dice en warnings.
func (a *API) writeNotices(ctx context.Context, c caller, cp conv.Project, p store.Project, files commitFiles, out *commitOut) {
	ctx, cancel := context.WithTimeout(ctx, writeNoticesWait)
	defer cancel()
	if len(files) == 0 || !a.member(ctx, c, p) || !a.can(ctx, c, authz.ProjectRead, p) {
		return
	}
	paths := make([]string, len(files))
	for i, f := range files {
		paths[i] = f.Path
	}
	var unknown bool
	if out.TrunkRed, unknown = a.trunkRed(ctx, c, p, paths); unknown {
		out.Warnings = append(out.Warnings, "No se pudo saber si el tronco está en rojo: míralo antes de seguir.")
	}
	var err error
	if out.Notes, out.MoreNotes, err = a.pathNotes(ctx, cp, paths...); err != nil {
		slog.WarnContext(ctx, "escritura: no se pudieron leer las notas", "proyecto", p.ID, "error", err)
		out.Warnings = append(out.Warnings, "No se pudieron leer las notas que otros dejaron sobre estas rutas.")
	}
	if a.t.SearchDB == nil {
		return
	}
	intents, err := autoria.IntentsOn(ctx, a.t.SearchDB, p.ID, time.Now(), paths...)
	if err != nil {
		slog.WarnContext(ctx, "escritura: no se pudieron leer los avisos", "proyecto", p.ID, "error", err)
		out.Warnings = append(out.Warnings, "No se pudo leer si alguien más avisó que está tocando estas rutas.")
		return
	}
	for _, i := range intents {
		// El puesto con el nombre de la cuenta que escribe es suyo; con otro nombre no se sabe quién escribe: va.
		if !strings.EqualFold(i.Agent, c.actor.Handle) || !strings.EqualFold(i.Account, c.actor.Handle) {
			out.Intents = append(out.Intents, intentView(i))
		}
	}
}
