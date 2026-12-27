package web

import (
	"encoding/base64"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/textos"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
)

// Lo que sigue a poner o usar el segundo factor: volver adonde se iba cuando lo exigió una organización y avisar de los
// códigos de recuperación que quedan.

// factorReturnCookie guarda qué página pidió la cuenta cuando una organización le exigió un factor. Solo es una dirección de
// esta web: al volver se comprueban los permisos como en cualquier visita.
const factorReturnCookie = "jighub_tras_factor"

func (s *Server) rememberFactorReturn(w http.ResponseWriter, r *http.Request, user uuid.UUID) {
	// Un trozo de página o una petición de datos no son adonde volver.
	if r.Method != http.MethodGet || wantsJSON(r) || (r.Header.Get("HX-Request") != "" && r.Header.Get("HX-Boosted") == "") {
		return
	}
	if to := r.URL.RequestURI(); vbase.SafeReturn(to) {
		s.auth.SetCookie(w, factorReturnCookie, base64.RawURLEncoding.EncodeToString([]byte(user.String()+" "+to)), 30*time.Minute)
	}
}

// takeFactorReturn saca (una sola vez) la dirección guardada para esa cuenta; "" si no hay, es de otra o no es de fiar.
func (s *Server) takeFactorReturn(w http.ResponseWriter, r *http.Request, user uuid.UUID) string {
	c, err := r.Cookie(factorReturnCookie)
	if err != nil {
		return ""
	}
	s.auth.SetCookie(w, factorReturnCookie, "", -1)
	b, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil {
		return ""
	}
	to, ok := strings.CutPrefix(string(b), user.String()+" ")
	if !ok || !vbase.SafeReturn(to) {
		return ""
	}
	return to
}

// recoveryCodeNotice deja el aviso de que se gastó un código de recuperación y cuántos quedan.
func (s *Server) recoveryCodeNotice(w http.ResponseWriter, r *http.Request, user uuid.UUID) {
	ctx := r.Context()
	st, err := s.twofactor.Status(ctx, user)
	if err != nil {
		slog.ErrorContext(ctx, "dos pasos: no se pudieron contar los códigos de recuperación", "error", err)
		return
	}
	msg := textos.CuentasLlaveSinCodigos.T(ctx)
	if st.RecoveryLeft > 0 {
		msg = textos.CuentasLlaveCodigoGastado.T(ctx, st.RecoveryLeft)
	}
	s.avisoSet(w, "aviso", msg+ui.FlashLinkSep+"/ajustes/dos-pasos")
}
