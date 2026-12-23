package api

// Último uso de los tokens de SCIM y de los secretos de aplicación (internal/tokens/usos.go). Lo demás está en
// /api/v1/user/sessions.
//
//	GET /api/v1/user/credential-uses

import (
	"net/http"
	"time"

	"jighub/internal/authz"
)

const credentialUsesRoute = "/api/v1/user/credential-uses"

type credentialUseJSON struct {
	ID           string     `json:"id"`
	Kind         string     `json:"kind"` // scim | secreto_de_aplicacion
	Name         string     `json:"name"`
	Organization string     `json:"organization,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	LastUsedAt   *time.Time `json:"last_used_at,omitempty"`
	LastIP       string     `json:"last_ip,omitempty"` // desde donde se usó por última vez
}

type credentialUseListJSON struct {
	Credentials []credentialUseJSON `json:"credentials"`
}

func (a *API) registerCredentialUses() {
	a.handle("GET "+credentialUsesRoute, a.need(a.credentialUses))
}

func init() {
	crossOrg["GET "+credentialUsesRoute] = "son las credenciales de quien las pide y de las organizaciones que posee"
	docs["GET "+credentialUsesRoute] = opDoc{Tag: tCuenta, Summary: "Último uso de tokens de SCIM y secretos de aplicación", Perm: authz.AccountSessions,
		Resp: credentialUseListJSON{},
		Desc: "Los tokens de SCIM vigentes de las organizaciones que posees y los secretos de cliente de tus aplicaciones y las de ellas, con " +
			"cuándo y desde qué IP se usaron por última vez. Las de una organización piden además org.security.read. Sesiones, tokens y aplicaciones " +
			"autorizadas están en `GET /api/v1/user/sessions`."}
}

func (a *API) credentialUses(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.exposedViewer(w, r, c) {
		return
	}
	found, err := a.d.Tokens.CredentialUses(r.Context(), c.actor)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	out := credentialUseListJSON{Credentials: make([]credentialUseJSON, 0, len(found))}
	for _, x := range found {
		out.Credentials = append(out.Credentials, credentialUseJSON{ID: x.ID.String(), Kind: x.Kind, Name: x.Name, Organization: x.Org,
			CreatedAt: x.Created, LastUsedAt: when(x.LastUsed), LastIP: x.LastIP})
	}
	w.Header().Set("Cache-Control", "no-store")
	ok(w, out)
}
