package api

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"jighub/internal/jigd"
	"jighub/internal/terminalid"
)

// recoverAPIJSON es cómo reponer sin jig lo que el verificador revirtió: revertir la reversión. Va junto a `recover`, que es
// la orden de jig.
type recoverAPIJSON struct {
	Method string `json:"method"`
	Path   string `json:"path"`            // revierte @revert_tx
	Trunk  string `json:"trunk,omitempty"` // en un tronco de versión va además en el cuerpo
	JH     string `json:"jh"`
	Note   string `json:"note"`
}

const recoverNote = `Revierte la reversión y repone el cambio tal cual. Con {"dry_run":true} solo dice qué pasaría; para hacerlo, {"motive":"…"}. ` +
	`Si el proyecto exige revisión, va por propuesta.`

const recoverTrunkNote = `Revierte la reversión y repone el cambio tal cual en su tronco: el cuerpo lleva "trunk". Con "dry_run":true solo dice ` +
	`qué pasaría; para hacerlo, "motive".`

// recoverableIn pone en la reversión cómo reponerla por la API o con jh. trunk es su tronco ("" principal); en el de una
// propuesta no se revierte así.
func (x revertJSON) recoverableIn(org, project, trunk string) revertJSON {
	if trunk == jigd.Principal {
		trunk = ""
	}
	if x.RevertTx == 0 || strings.HasPrefix(trunk, "propuesta/") {
		return x
	}
	tx := strconv.FormatUint(x.RevertTx, 10)
	x.RecoverAPI = &recoverAPIJSON{
		Method: http.MethodPost,
		Path:   "/api/v1/projects/" + url.PathEscape(org) + "/" + url.PathEscape(project) + "/changes/" + tx + "/revert",
		JH:     terminalid.Nombre + " revertir " + org + "/" + project + " @" + tx,
		Note:   recoverNote,
	}
	if trunk != "" {
		x.RecoverAPI.Trunk = trunk
		x.RecoverAPI.JH += " --tronco " + trunk
		x.RecoverAPI.Note = recoverTrunkNote
	}
	return x
}
