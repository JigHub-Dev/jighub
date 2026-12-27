package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"jighub/internal/auth"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/obs"
	"jighub/internal/sobrecarga"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
	"jighub/internal/web/vistas/vbase"
)

// statusClientGone es el 499 de nginx: quien pidió se fue antes de la respuesta. No es un fallo nuestro ni se registra como tal.
const statusClientGone = 499

// clientGone dice si la petición la canceló quien pedía (no el plazo del freno).
func clientGone(ctx context.Context) bool {
	return errors.Is(ctx.Err(), context.Canceled) && !sobrecarga.TimedOut(ctx)
}

// unreadSessionError es la página de un rechazo que sale sin leer la sesión: sus salidas valen con y sin ella.
func unreadSessionError(r *http.Request, code int, head, detail string) vbase.ErrVM {
	back := "/"
	if ref, err := url.Parse(r.Referer()); err == nil && ref.Host == r.Host && vbase.SafeReturn(ref.RequestURI()) && !vbase.PersonalLink(ref.RequestURI()) {
		back = ref.RequestURI()
	}
	return vbase.ErrVM{Page: vbase.Page{Title: head, SesionSinLeer: true}, Code: code, Head: head, Detail: detail, Back: back}
}

// errorVM arma la página de error. tech solo llega a quien administra la instalación.
func (s *Server) errorVM(r *http.Request, code int, head, detail, tech string) vbase.ErrVM {
	vm := vbase.ErrVM{Page: vbase.Page{Title: head}, Code: code, Head: head, Detail: detail}
	u, ok := s.currentUser(r)
	if ok {
		vm.User = &u
	} else if code == http.StatusForbidden || code == http.StatusNotFound {
		// «Entrar» vuelve a donde se iba; tras un envío, a la página desde la que se mandó. Sale solo de la petición.
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			vm.Back = r.URL.RequestURI()
		} else {
			vm.Back = s.refererPath(r, "")
		}
	}
	if code >= http.StatusInternalServerError {
		vm.RequestID = obs.RequestID(r.Context())
		if ok && u.IsInstanceAdmin {
			vm.Tech = tech
		}
	}
	vm.ProjHref, vm.ProjName = s.errorProject(r, vm.User)
	return vm
}

// ownFault anota en el registro un fallo nuestro y devuelve lo que lee la persona: la frase y el identificador de la petición,
// con el que quien administra lo encuentra. El error nunca sale en la respuesta.
func ownFault(ctx context.Context, msg string, err error) string {
	msg = ourText(ctx, msg)
	slog.ErrorContext(ctx, "fallo al atender", "aviso", msg, "error", err)
	if id := obs.RequestID(ctx); id != "" {
		msg += textos.ProyectoVariosIdentificadorFallo.T(ctx, id)
	}
	return msg
}

// ourText traduce las frases fijas que otros archivos pasan como texto (formNotSaved y las de passkey).
func ourText(ctx context.Context, msg string) string {
	switch msg {
	case formNotSaved:
		return textos.ProyectoVariosNoPudimosGuardar.T(ctx)
	case ceremonyNotStarted:
		return textos.ProyectoVariosPasskeyNoEmpezada.T(ctx)
	case ceremonyNotDone:
		return textos.ProyectoVariosPasskeyNoTerminada.T(ctx)
	}
	return msg
}

// messageFor es el texto de un error escrito para la persona; de cualquier otro, `ours`.
func messageFor(ctx context.Context, err error, ours string) string {
	if isUserFacing(err) {
		return idioma.Mensaje(ctx, err)
	}
	return ownFault(ctx, ours, err)
}

// keptText es el aviso de un formulario rechazado que se vuelve a pintar con lo escrito.
func keptText(why string) string {
	return keptTextIn(idioma.Con(context.Background(), string(idioma.ES)), why)
}

// keptTextIn es keptText en el idioma de ctx.
func keptTextIn(ctx context.Context, why string) string {
	if !strings.HasSuffix(why, ".") {
		why += "."
	}
	return why + textos.ProyectoVariosSigueEnFormulario.T(ctx)
}

// notSaved es el aviso de un formulario que no se guardó y que se vuelve a pintar con lo escrito.
func notSaved(ctx context.Context, err error) string {
	return keptTextIn(ctx, messageFor(ctx, err, formNotSaved))
}

var formNotSaved = textos.ProyectoVariosNoPudimosGuardar.En(idioma.ES)

// ceremonyFail contesta en JSON a una ceremonia de passkey que no pasó. status es el de un motivo que la persona puede leer.
func (s *Server) ceremonyFail(w http.ResponseWriter, r *http.Request, status int, err error, ours string) {
	msg := ""
	switch {
	case errors.Is(err, auth.ErrSinPasskeys):
		status, msg = http.StatusConflict, idioma.Mensaje(r.Context(), auth.ErrSinPasskeys)
	case errors.Is(err, auth.ErrPasskey): // lo que añade la biblioteca es técnico
		slog.InfoContext(r.Context(), "passkey no verificada", "error", err)
		msg = idioma.Mensaje(r.Context(), auth.ErrPasskey)
	case isUserFacing(err), errors.Is(err, auth.ErrSetupClosed), errors.Is(err, auth.ErrInviteClosed), errors.Is(err, auth.ErrNeedProvenEmail), errors.Is(err, auth.ErrDomainNotAllowed):
		msg = idioma.Mensaje(r.Context(), err)
	default:
		status, msg = http.StatusInternalServerError, ownFault(r.Context(), ours, err)
	}
	s.writeJSON(w, status, map[string]string{"error": msg})
}

// Van en español y ownFault las traduce al enseñarlas.
var (
	ceremonyNotStarted = textos.ProyectoVariosPasskeyNoEmpezada.En(idioma.ES)
	ceremonyNotDone    = textos.ProyectoVariosPasskeyNoTerminada.En(idioma.ES)
)

// hiloIlegible es la respuesta de una escritura que se guardó pero cuyo hilo no se pudo volver a leer: nunca sale con un 2xx,
// porque el navegador lo tomaría por bueno, cerraría la caja y la persona lo escribiría otra vez.
type hiloIlegible struct {
	Error string `json:"error"`
}

func unreadThread(ctx context.Context, err error) hiloIlegible {
	return hiloIlegible{ownFault(ctx, textos.ProyectoVariosGuardadoSinLeer.T(ctx), err)}
}

// writeThread escribe el hilo repintado tras una escritura.
func (s *Server) writeThread(w http.ResponseWriter, status int, v any) {
	if _, unread := v.(hiloIlegible); unread {
		status = http.StatusInternalServerError
	}
	s.writeJSON(w, status, v)
}

// fail pinta la página de error. En un 500 o un 502 el detalle de quien llama es técnico: va al registro y a quien administra.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, code int, head, detail string) {
	if code >= http.StatusInternalServerError && sobrecarga.TimedOut(r.Context()) { // el plazo del freno, no un fallo nuestro
		code, head, detail = http.StatusServiceUnavailable, textos.ProyectoVariosTardoDemasiado.T(r.Context()), sobrecarga.Code.TimeoutMessageIn(r.Context())
		tope.SetRetryAfter(w.Header(), sobrecarga.RetryAfter)
		r = afterTimeout(r)
	}
	if code >= http.StatusInternalServerError && clientGone(r.Context()) {
		w.WriteHeader(statusClientGone)
		return
	}
	// Un 500 porque jigd se cortó o no contesta no es «un fallo de jighub»: se dice qué pasó y si pudo quedar hecho.
	if lost := jigd.Unanswered(r.Context()); lost != nil && (code == http.StatusInternalServerError || code == http.StatusBadGateway) {
		slog.ErrorContext(r.Context(), "página de error por jigd sin respuesta", "titular", head, "detalle", detail, "error", lost)
		code, head, detail = http.StatusServiceUnavailable, textos.ProyectoVariosNoResponde.T(r.Context()), jigd.PlainIn(r.Context(), lost)
		if jigd.MaybeDone(lost) {
			head = textos.ProyectoVariosNoSabemosSiSeHizo.T(r.Context())
		}
	}
	tech := ""
	if code == http.StatusInternalServerError || code == http.StatusBadGateway {
		slog.ErrorContext(r.Context(), "página de error", "código", code, "titular", head, "detalle", detail)
		// failGeneric: lo que lee cualquiera cuando el fallo es nuestro; el detalle no le sirve y puede contar de más.
		detail, tech = textos.ProyectoVariosFalloDeJighub.T(r.Context()), detail
	}
	s.renderError(w, r, s.errorVM(r, code, head, detail, tech))
}

// errorProject da el proyecto dentro del que está la ruta si quien mira puede verlo. La portada del proyecto no cuenta:
// un enlace a la página que acaba de fallar no es una salida.
func (s *Server) errorProject(r *http.Request, u *store.User) (href, name string) {
	seg := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(seg) < 3 || reserved[seg[0]] {
		return "", ""
	}
	org, err := s.q.GetOrgBySlug(r.Context(), seg[0])
	if err != nil {
		return "", ""
	}
	p, err := s.q.GetProject(r.Context(), store.GetProjectParams{OrgID: org.ID, Slug: seg[1]})
	if err != nil || !s.canView(r.Context(), p, u) {
		return "", ""
	}
	return vbase.ProjectRef{Org: org, Project: p}.Base() + "/", p.Name
}
