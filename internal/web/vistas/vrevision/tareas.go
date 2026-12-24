package vrevision

import (
	"jighub/internal/tasks"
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
func groupText(d tasks.Definition) string {
	then := "la segunda espera su turno"
	if d.ReplaceWaiting {
		then = "la nueva sustituye a la que espera turno"
	}
	return "Grupo «" + d.Group() + "»: " + then + "."
}

// Lo que la tarea no hace mientras nadie que administra la acepte.
func acceptMissing(d tasks.Definition) string {
	switch {
	case !d.HasSecrets() && !d.Automatic():
		return "Un agente (o quien use jh o la API) no la ejecuta hasta que alguien que administra la acepte."
	case !d.HasSecrets():
		return "Corre sola: no se lanza hasta que alguien que administra la acepte."
	case d.Automatic():
		return "Usa secretos y corre sola: ni se lanza ni los recibe hasta que alguien que administra la acepte."
	}
	return "Usa secretos: no los recibe hasta que alguien que administra la acepte."
}

// acceptGrants es lo que se concede al aceptar.
func acceptGrants(d tasks.Definition) string {
	switch {
	case !d.HasSecrets() && !d.Automatic():
		return "Al aceptar, un agente que pueda entrar cambios podrá ejecutarla en las máquinas del proyecto, sobre la punta y con los parámetros que declara."
	case !d.HasSecrets():
		return "Al aceptar, se lanzará sola en las máquinas del proyecto, y un agente que pueda entrar cambios podrá ejecutarla."
	case d.Automatic():
		return "Al aceptar, se lanzará sola, y esta orden y todo lo que ejecute podrá leer esos secretos en una máquina autorizada."
	}
	return "Al aceptar, esta orden y todo lo que ejecute podrá leer esos secretos en una máquina autorizada."
}

const acceptScripts = "Sin secretos en las máquinas, la aceptación cubre lo escrito en jig.toml, no los guiones ni los archivos que la orden llame: un cambio en ellos corre sin volver a pedirla."

// watchText dice qué se vigila de una tarea que corre donde hay secretos.
func watchText(d tasks.Definition) string {
	if len(d.Paths) == 0 {
		return "Se vigila todo el árbol: cualquier cambio en el proyecto vuelve a pedir la aprobación."
	}
	return "Se vigilan jig.toml (esta tarea) y estas rutas: " + strings.Join(d.Paths, ", ") + ". Lo demás que la orden llame corre sin volver a pedirla."
}

// holdDiff es la comparación entre lo último aprobado y lo que se ve.
func holdDiff(vm TareasVM, row TareaRow) string {
	return vm.Ref.Base() + "/comparar/@" + strconv.FormatUint(row.Hold.Since, 10) + "..@" + strconv.FormatUint(vm.Tx, 10)
}

// gatedTask dice si la tarea se aprueba con su código.
func gatedTask(row TareaRow) bool { return row.Def.HasSecrets() || row.Hold.Waiting() }
