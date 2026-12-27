package webhooks

import (
	"context"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// Las tareas en runners (docs/diseno/TAREAS-EN-RUNNERS.md): como lo demás del enjambre, solo para quien lo marca y para los
// miembros al recoger eventos. Nunca el registro ni el porqué escrito.

// TaskRunFinished avisa de que una ejecución acabó, bien o mal.
func (b Bridge) TaskRunFinished(ctx context.Context, p store.Project, run store.TaskRun) {
	ctx, cancel := detached(ctx)
	defer cancel()
	org, full, ok := b.project(ctx, p.ID)
	if !ok {
		return
	}
	ev := Event{ID: uuid.NewSHA1(uuid.NameSpaceURL, []byte("jighub:"+TaskFinished+":"+run.ID.String())), Org: org, Project: full,
		Type: TaskFinished, Actor: run.ActorName, Data: map[string]any{"id": run.ID.String(), "task": run.Task, "tx": uint64(run.Tx),
			"state": run.State, "url": b.S.ProjectURL(org, full, "/tareas/ejecuciones/"+run.ID.String())}}
	b.record(ctx, ev, run.ActorID, uint64(run.Tx))
	b.S.Emit(ctx, ev)
}

// TaskWaiting avisa de que una tarea espera aprobación; key distingue una espera de otra, para que la misma salga una vez.
func (b Bridge) TaskWaiting(ctx context.Context, p store.Project, task string, since uint64, key string) {
	ctx, cancel := detached(ctx)
	defer cancel()
	org, full, ok := b.project(ctx, p.ID)
	if !ok {
		return
	}
	data := map[string]any{"task": task, "url": b.S.ProjectURL(org, full, "/tareas")}
	if since > 0 {
		data["tx"] = since
	}
	ev := Event{ID: uuid.NewSHA1(uuid.NameSpaceURL, []byte("jighub:"+TaskHeld+":"+key)), Org: org, Project: full, Type: TaskHeld, Data: data}
	b.record(ctx, ev, nil, txOf(data["tx"]))
	b.S.Emit(ctx, ev)
}

// taskOutcome dice cómo acabó una ejecución (los estados de internal/tasks).
func taskOutcome(d map[string]any) string {
	text := map[string]string{"ok": "terminó bien", "failed": "falló", "expired": "caducó sin máquina", "lost": "perdió su máquina", // idioma: no
		"canceled": "se canceló"}[str(d, "state")] // idioma: no
	if text == "" {
		text = "terminó" // idioma: no
	}
	return "la tarea «" + str(d, "task") + "» " + text + " en @" + strconv.FormatUint(txOf(d["tx"]), 10) // idioma: no
}
