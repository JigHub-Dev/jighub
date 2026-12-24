package api

import (
	"encoding/json"
	"net/http"

	"jighub/internal/jigd"
	"jighub/internal/rls"
)

// Lo que hace falta saber antes de subir código (`jig push`, `jh subir`): la dirección de jig, el espacio personal de quien llama y
// los topes. Los topes son los que anuncia jigd y, con uno que no los anuncia, los de la configuración de la instalación.

type uploadInfoJSON struct {
	// JigRemote es la dirección de jig; vacía si esta instalación no recibe repositorios por red.
	JigRemote string `json:"jig_remote"`
	// PersonalOrg es el espacio personal de quien llama; un agente no tiene.
	PersonalOrg string `json:"personal_org,omitempty"`
	// Los topes; 0 es «no se sabe» o «sin tope». MaxUploadBytes es el de un paquete de git (lo que va sobre cambios hechos en
	// jighub), no el del total de una historia.
	MaxUploadBytes int64 `json:"max_upload_bytes"`
	MaxFileBytes   int64 `json:"max_file_bytes"`
	MaxFiles       int64 `json:"max_files"`
	MaxCommits     int64 `json:"max_commits"`
	// LeavesOut: al subir a un proyecto vacío, jigd deja fuera y lista los archivos que no entran (grandes, generados o
	// ignorados) en lugar de rechazar la subida, y no mira el tope de confirmaciones. Sobre uno con historia valen los topes.
	LeavesOut bool `json:"leaves_out"`
	// NewProjectsLeft es cuántos proyectos puede crear todavía quien llama en 24 horas; no sale si no tiene ese tope.
	NewProjectsLeft *int `json:"new_projects_left,omitempty"`
	// JigAgent: un agente puede usar `jig` desde otra máquina solo con su token (`jh jig`). Solo sale si jigd sabe cortar al
	// momento lo ya firmado.
	JigAgent bool `json:"jig_agent,omitempty"`
}

const uploadInfoRoute = "GET /api/v1/user/upload"

func init() {
	docs[uploadInfoRoute] = opDoc{Tag: tCuenta, Summary: "Lo que hace falta para subir un repositorio", Resp: uploadInfoJSON{},
		Desc: "La dirección de jig para `jig push` (o `jig git upload`, si vienes de Git), tu espacio personal y los topes de una subida (0: no se sabe o sin tope). " +
			"Con `leaves_out`, los archivos que no entran se quedan fuera en lugar de rechazar la subida a un proyecto vacío. " +
			"`new_projects_left` son los proyectos que aún puedes crear en 24 horas (no sale si no hay tope)."}
}

func (a *API) uploadInfo(w http.ResponseWriter, r *http.Request, c caller) {
	ctx := r.Context()
	out := uploadInfoJSON{MaxUploadBytes: a.t.UploadMaxMB << 20, MaxFileBytes: jigd.UploadFileBytes, MaxFiles: a.t.UploadMaxFiles, MaxCommits: jigd.UploadCommits}
	if a.onb != nil {
		out.JigRemote = a.onb.Remote
	}
	out.JigAgent = out.JigRemote != "" && a.t.JigAgent != nil && a.t.JigAgent(ctx)
	if a.t.JD != nil {
		// Sin respuesta de jigd quedan los de la configuración: la subida dirá lo suyo.
		if l, err := a.t.JD.UploadLimits(ctx); err == nil && l != nil {
			out.MaxUploadBytes, out.MaxFileBytes, out.MaxFiles, out.MaxCommits, out.LeavesOut = l.LandMaxBytes, l.MaxFileBytes, l.FilesPerProject, l.PushCommits, true
		}
	}
	if a.onb != nil && a.onb.Daily != nil {
		// Sin respuesta no se dice: el alta lo comprueba igual.
		if n, limited, err := a.onb.Daily.Left(ctx, c.actor.ID); err == nil && limited {
			out.NewProjectsLeft = &n
		}
	}
	if id, err := a.d.Q.PersonalSpaceOf(rls.Maintenance(ctx, "espacio personal para subir un repositorio"), c.actor.ID); err == nil {
		if org, err := a.d.Q.GetOrg(rls.WithOrg(ctx, id), id); err == nil {
			out.PersonalOrg = org.Slug
		}
	}
	_ = json.NewEncoder(w).Encode(out)
}
