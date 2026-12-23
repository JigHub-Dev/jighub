package jigd

import (
	"fmt"

	"jighub/internal/scope"
)

// Qué pide cada operación cuando jighub habla con jigd por red: la clase de jig (crates/jig-server/src/net/scope.rs) y quién firma.
// Es la única tabla: el transporte saca de aquí el alcance y la identidad, y el emisor (internal/jigdauth) comprueba con las
// reglas de jighub que quien firma puede hacer esa clase de cosa. Por el socket local no interviene. La única excepción a la
// tabla es CloseRetiredTrunk (cierre.go).
//
// TestAlcanceDeCadaOperacion falla si jighub registra una operación sin fila aquí, y TestRealAlcances contrasta las filas con
// lo que pide un jigd de verdad.

type signer uint8

const (
	byService signer = iota // la identidad de servicio de jighub
	byPerson                // solo una persona: al servicio el emisor no se la da
	byEither                // la persona si la petición la nombra (WithIdentity); si no, el servicio
)

type opScope struct {
	class string
	by    signer
	also  string // clase que jig pide además sobre todo el servidor (`all:<clase>`)
	own   string // clase que se pide además sobre el mismo proyecto (`project:<nombre>:<clase>`)
}

var opScopes = map[string]opScope{}

func init() {
	rows := []struct {
		scope opScope
		ops   []string
	}{
		{opScope{class: scope.Read}, []string{
			"ping", "projects", "log", "show", "diff", "cat", "tree", "blame", "why", "search", "events", "board", "queue",
			"runs", "tests", "folders", "concerns", "verify_status", "approvals", "approval", "approval_policy", "zone_for",
			"git_mirror", "git_index", "git_bundle", "markers", "trunks", "derivatives", "project_info", "import_status", "stats", "cuts",
			"notices", "usage", "freezes",
		}},
		{opScope{class: scope.Read, also: scope.Create}, []string{"project_copy"}},
		{opScope{class: scope.Land, by: byPerson}, []string{"land", "blob_missing", "blob_put", "cuts_resolve"}},
		// Lo que responde `revert` (sobre todo su ensayo) es la historia del proyecto: jig pide además leerlo.
		{opScope{class: scope.Land, own: scope.Read, by: byPerson}, []string{"revert"}},
		{opScope{class: scope.Trunk, by: byPerson}, []string{"graft", "trunk_create", "trunk_close", "mark_create", "mark_move", "mark_delete"}},
		{opScope{class: scope.Approve, by: byPerson}, []string{"approve", "reject"}},
		// La copia de una revisión posterior: jig la firma con quien diga el token.
		{opScope{class: scope.Note, by: byPerson}, []string{"note"}},
		{opScope{class: scope.Create}, []string{"project_create"}},
		// Un jigd que solo aloja (`host_only`) no lee una carpeta suya para nadie que llegue por red sin `all:admin` (jig @321), y jighub
		// importa de la carpeta donde clonó. El emisor lo firma solo para una importación que él mismo comprueba (jigdauth/importar.go);
		// los permisos del proyecto van para atar el token a su nombre.
		{opScope{class: scope.Create, own: scope.Admin, also: scope.Admin}, []string{"git_import"}},
		// Las ventanas de congelación las pone jighub como servicio: quién puede ponerlas ya lo comprobó él.
		{opScope{class: scope.Admin}, []string{"verify_cancel", "freeze_set", "freeze_remove"}},
		// Como `git_import`: `git_push` lee el clon del espejo, una carpeta de jighub, y el emisor solo lo firma para un espejo que él
		// mismo comprueba (jigdauth/espejar.go).
		{opScope{class: scope.Admin, also: scope.Admin}, []string{"git_push"}},
		{opScope{class: scope.Admin, by: byEither}, []string{"project_access", "project_delete"}},
		// El tope de disco lo decide jighub, también cuando la petición que lo provoca es de una persona. De quién es un proyecto
		// (qué runners lo prueban), también: jig se lo pide a quien administra el servidor.
		{opScope{class: scope.Admin, also: scope.Admin}, []string{"project_quota", "project_group"}},
		{opScope{class: scope.Runners}, []string{"runner_revoke"}},
		// La cola de tareas: una clase estrecha que no deja hacer nada más (tareas.go). La firma el servicio: también hay disparadores.
		{opScope{class: scope.Jobs}, []string{"job_submit", "job_status", "job_cancel"}},
	}
	for _, r := range rows {
		for _, op := range r.ops {
			opScopes[op] = r.scope
		}
	}
}

// scopeFor devuelve el alcance que pide op sobre project y si la firma la persona de la petición, cuando la hay.
func scopeFor(op, project string) (want string, person bool, err error) {
	e, ok := opScopes[op]
	if !ok {
		return "", false, &Error{Op: op, Code: CodeOutdated, Message: "jighub no sabe qué permiso pide «" + op + "» y no la envía"}
	}
	person = e.by != byService
	switch {
	case e.class == scope.Runners:
		if runnerRevokeScope == "" {
			return "", false, &Error{Op: op, Code: CodeOutdated, Message: "jig no tiene todavía un alcance propio para «" + op + "» y jighub no pide `all:admin` para esto"}
		}
		return runnerRevokeScope, person, nil
	case e.class == scope.Read:
		want = scope.All(scope.Read)
	case !scope.ValidProject(project):
		return "", false, &Error{Op: op, Code: "InvalidArgument", Message: fmt.Sprintf("«%s» no es un nombre de proyecto que jigd admita", project)}
	default:
		want = scope.Project(project, e.class)
		if e.own != "" {
			want += " " + scope.Project(project, e.own)
		}
	}
	if e.also != "" {
		want += " " + scope.All(e.also)
	}
	return want, person, nil
}
