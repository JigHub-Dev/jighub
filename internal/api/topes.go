package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/tokens"
	"jighub/internal/tope"
)

// Topes comunes a todas las rutas. El del cuerpo lo ponen el servidor (16 MiB para /api/) y cada lector, que aprieta el suyo.
const (
	// maxQuery es lo más larga que puede ser la consulta de una dirección: sobra para un cursor y una búsqueda escrita a mano.
	maxQuery = 4 << 10
	// Plazo de una petición: lo que no haya terminado se cancela con su consulta a la base o a jigd.
	readDeadline  = time.Minute
	writeDeadline = 3 * time.Minute
)

// bounded aplica los topes antes de entrar en la ruta. Con falso ya contestó.
func bounded(w http.ResponseWriter, r *http.Request) (*http.Request, context.CancelFunc, bool) {
	if len(r.URL.RawQuery) > maxQuery {
		fail(w, http.StatusRequestURITooLong, "invalid_request", "La consulta de la dirección es demasiado larga (máximo 4 KiB).")
		return r, nil, false
	}
	// Ningún nombre, texto ni búsqueda lleva un NUL, y la base contesta a uno con un 500.
	if strings.Contains(r.URL.RawQuery, "%00") || strings.Contains(r.URL.EscapedPath(), "%00") {
		fail(w, http.StatusBadRequest, "invalid_request", "La dirección trae un carácter nulo (%00): quítalo y repite.")
		return r, nil, false
	}
	d := writeDeadline
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		d = readDeadline
	}
	if r.Method == http.MethodPost && IsIssueArchiveUpload(r.URL.EscapedPath()) {
		d = issueUploadDeadline
	}
	if r.Method == http.MethodPost && IsReleaseAssetUpload(r.URL.EscapedPath()) {
		d = issueUploadDeadline // el mismo plazo: es otro archivo grande
	}
	// El archivo del código tarda lo que tarde en salir: como en la web, va sin plazo, y a quien lee a gotas lo corta tope.Sender.
	if (r.Method == http.MethodGet || r.Method == http.MethodHead) && (isCodeArchive(r.URL.EscapedPath()) || isRawFile(r)) {
		ctx, cancel := context.WithCancel(r.Context())
		return r.WithContext(ctx), cancel, true
	}
	ctx, cancel := context.WithTimeout(r.Context(), d)
	return r.WithContext(ctx), cancel, true
}

// payer es quién responde por lo que gasta un token: la persona y, si es un agente, su responsable (persona u
// organización, y entonces org es true). Ni varios tokens ni varios agentes multiplican los límites.
func (a *API) payer(ctx context.Context, pr tokens.Principal) (who uuid.UUID, org bool) {
	if pr.Actor.Kind == "agent" {
		if u, err := a.d.Q.GetUser(ctx, pr.Actor.ID); err == nil {
			if u.ResponsibleUserID != nil {
				return *u.ResponsibleUserID, false
			}
			if u.ResponsibleOrgID != nil {
				return *u.ResponsibleOrgID, true
			}
		}
	}
	return pr.Actor.ID, false
}

// rateKey es la cuenta a la que se cargan las peticiones de un token.
func rateKey(payer uuid.UUID) string { return "actor:" + payer.String() }

// BadToken cuenta un token no válido desde esa dirección, con el cupo de un anónimo. Con ok falso ya no hay que anotarlo en
// la auditoría ni contestar otra cosa que 429. Lo comparten la API y /mcp.
func (a *API) BadToken(ip string) (retry time.Duration, ok bool) {
	_, reset, ok := a.lim.take("bad:"+tope.OriginKey(ip), a.anonLimit())
	if ok {
		return 0, true
	}
	return max(time.Until(reset), time.Second), false
}

// BadTokensPerMinute es cuántos tokens no válidos por minuto admite una dirección (BadToken): el ritmo de un anónimo.
func (a *API) BadTokensPerMinute() int { return a.anonLimit() }
