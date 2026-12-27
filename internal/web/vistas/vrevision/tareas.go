package vrevision

import (
	"context"
	"jighub/internal/tasks"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"strconv"
	"strings"
)

// Estado de la aceptación de una tarea con secretos o que corre sola.
const (
	AcceptNone    = "falta"
	AcceptChanged = "cambio"
	AcceptCurrent = "vigente"
	AcceptStale   = "codigo" // la definición es la aceptada, pero el código que ejecuta donde hay secretos, no
)

// TareaRow es una tarea en la pestaña.
type TareaRow struct {
	Def         tasks.Definition
	When        string
	Fingerprint string
	Accept      string     // acceptNone, acceptChanged, acceptStale o acceptCurrent: toda tarea se puede aceptar
	Hold        tasks.Hold // lo que espera aprobación donde hay secretos
	Accepted    tasks.Acceptance
	Last        *tasks.LastRun // solo para miembros
	CanRun      bool
	Badge       string // lo que se pega en un README; solo en un proyecto público
}

// TareasVM es la pestaña «Tareas».
type TareasVM struct {
	vbase.Page
	Ref       vbase.ProjectRef
	Tx        uint64
	Rows      []TareaRow
	NoSupport bool   // este jig todavía no sabe de tareas
	Problem   string // por qué no se pueden leer
	NoMachine string // por qué no se lanza nada solo; solo para miembros
	CanAdmin  bool
	Member    bool
}

// TareasSecretosVM es la pantalla de secretos y máquinas.
type TareasSecretosVM struct {
	vbase.Page
	Ref       vbase.ProjectRef
	Secrets   []tasks.SecretInfo
	Machines  []tasks.RunnerInfo
	Missing   []string // nombrados por alguna tarea y sin guardar
	NoSupport bool
	Retention tasks.Retention
}

// groupText dice qué pasa con la segunda del grupo de concurrencia.
func groupText(ctx context.Context, d tasks.Definition) string {
	if d.ReplaceWaiting {
		return textos.RevisionTroncoGrupoSustituye.T(ctx, d.Group())
	}
	return textos.RevisionTroncoGrupoEspera.T(ctx, d.Group())
}

// Lo que la tarea no hace mientras nadie que administra la acepte.
func acceptMissing(ctx context.Context, d tasks.Definition) string {
	switch {
	case !d.HasSecrets() && !d.Automatic():
		return textos.RevisionTroncoFaltaAgente.T(ctx)
	case !d.HasSecrets():
		return textos.RevisionTroncoFaltaSola.T(ctx)
	case d.Automatic():
		return textos.RevisionTroncoFaltaSecretosSola.T(ctx)
	}
	return textos.RevisionTroncoFaltaSecretos.T(ctx)
}

// acceptGrants es lo que se concede al aceptar.
func acceptGrants(ctx context.Context, d tasks.Definition) string {
	switch {
	case !d.HasSecrets() && !d.Automatic():
		return textos.RevisionTroncoDaAgente.T(ctx)
	case !d.HasSecrets():
		return textos.RevisionTroncoDaSola.T(ctx)
	case d.Automatic():
		return textos.RevisionTroncoDaSecretosSola.T(ctx)
	}
	return textos.RevisionTroncoDaSecretos.T(ctx)
}

// watchText dice qué se vigila de una tarea que corre donde hay secretos.
func watchText(ctx context.Context, d tasks.Definition) string {
	if len(d.Paths) == 0 {
		return textos.RevisionTroncoVigilaTodo.T(ctx)
	}
	return textos.RevisionTroncoVigilaRutas.T(ctx, strings.Join(d.Paths, ", "))
}

// holdDiff es la comparación entre lo último aprobado y lo que se ve.
func holdDiff(vm TareasVM, row TareaRow) string {
	return vm.Ref.Base() + "/comparar/@" + strconv.FormatUint(row.Hold.Since, 10) + "..@" + strconv.FormatUint(vm.Tx, 10)
}

// gatedTask dice si la tarea se aprueba con su código.
func gatedTask(row TareaRow) bool { return row.Def.HasSecrets() || row.Hold.Waiting() }
