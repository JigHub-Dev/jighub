package web

import (
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/auditstream"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Envío continuo de la auditoría (internal/auditstream, docs/diseno/auditoria-continua.md). Los destinos de una
// organización son de sus dueños (`/orgs/{org}/auditoria/envio`); los de la instalación, de quien la administra
// (`/admin/auditoria/envio`). Todo cambio pide confirmar la identidad.

// wireAuditStreams crea el servicio. Sale a internet con las mismas reglas que los webhooks.
func (s *Server) wireAuditStreams(master []byte) {
	s.envio = auditstream.New(s.q, s.quota, auditstream.Config{MasterKey: master, BaseURL: s.cfg.BaseURL, AllowPrivate: s.privateHooks()})
}

// AuditStreams devuelve el servicio de envío de la auditoría (main lo da a la cola de trabajos).
func (s *Server) AuditStreams() *auditstream.Service { return s.envio }

// streamAt es el ámbito de una petición: una organización o la instalación.
type streamAt struct {
	sc   auditstream.Scope
	org  *store.Organization // nil: la instalación
	role authz.Role
}

func (at streamAt) slug() string {
	if at.org == nil {
		return ""
	}
	return at.org.Slug
}

type streamFn func(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, at streamAt)

// orgStreams carga la organización y exige el permiso: leer su auditoría para mirar, sus ajustes para cambiar.
func (s *Server) orgStreams(perm authz.Action, h streamFn) acctFn {
	return func(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
		org, role, ok := s.loadOrg(w, r, c)
		if !ok {
			return
		}
		if !s.authz.Can(r.Context(), c.Actor, perm, authz.OrgRes(org.ID)) {
			s.fail(w, r, http.StatusForbidden, "Solo los dueños configuran el envío de la auditoría", "La auditoría de una organización, y a dónde se envía, son cosa de sus dueños.")
			return
		}
		h(w, r, u, c, streamAt{sc: auditstream.Scope{Org: org.ID}, org: &org, role: role})
	}
}

func instanceStreams(h streamFn) acctFn {
	return func(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
		h(w, r, u, c, streamAt{})
	}
}

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		type route struct {
			method, path string
			h            streamFn
			change       bool // cambia a dónde o si se envía: pide confirmar
		}
		routes := []route{
			{"GET", "", s.streamList, false},
			{"POST", "", s.streamCreate, true},
			{"GET", "/{id}", s.streamView, false},
			{"POST", "/{id}", s.streamUpdate, true},
			{"POST", "/{id}/estado", s.streamState, true},
			{"POST", "/{id}/reanudar", s.streamResume, true},
			{"POST", "/{id}/secreto", s.streamRotate, true},
			{"POST", "/{id}/borrar", s.streamDelete, true},
			{"POST", "/{id}/prueba", s.streamTest, false},
		}
		for _, rt := range routes {
			perm := authz.OrgAudit
			if rt.method == "POST" {
				perm = authz.OrgSettings
			}
			org, adm := s.orgStreams(perm, rt.h), instanceStreams(rt.h)
			if rt.change {
				org, adm = s.fresh(org), s.fresh(adm)
			}
			g.HandleFunc(rt.method+" /orgs/{org}/auditoria/envio"+rt.path, s.acct(org))
			g.HandleFunc(rt.method+" /admin/auditoria/envio"+rt.path, s.adminOnly(adm))
		}
	})
	for k, v := range map[string]string{
		auditstream.ActionCreated: "Añadió un destino para la auditoría",
		auditstream.ActionUpdated: "Cambió un destino de la auditoría",
		auditstream.ActionSecret:  "Rotó la clave de firma de un destino",
		auditstream.ActionOn:      "Encendió un destino de la auditoría",
		auditstream.ActionOff:     "Apagó un destino de la auditoría",
		auditstream.ActionResumed: "Reanudó el envío de la auditoría",
		auditstream.ActionPaused:  "Se pausó el envío de la auditoría",
		auditstream.ActionTested:  "Probó un destino de la auditoría",
		auditstream.ActionDeleted: "Quitó un destino de la auditoría",
		auditstream.ActionDropped: "Descartó eventos sin enviar de la auditoría",
	} {
		auditLabels[k] = v
	}
	auditKinds["audit_stream"] = "destino de auditoría"
}

// AuditStreamsVM son las pantallas del envío: la lista (con el formulario de alta) o un destino.
type AuditStreamsVM struct {
	Page
	Org     *OrgVM
	Base    string
	Audit   string // la página de la auditoría
	Now     time.Time
	Private bool
	// la lista
	Streams []auditstream.Stream
	Kind    string // clase del destino que se está añadiendo
	// un destino
	Stream *auditstream.Stream
	Secret string // clave de firma recién creada: se enseña una vez
}

func (s *Server) streamsVM(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, at streamAt) AuditStreamsVM {
	vm := AuditStreamsVM{Base: auditstream.Path(at.slug()), Now: time.Now(), Private: s.privateHooks()}
	const title = "Envío de la auditoría"
	if at.org == nil {
		vm.Audit = "/admin/auditoria"
		vm.Page = s.pageFor(w, r, u, title+" de la instalación", "admin", Crumb{Label: "Administración", Href: "/admin"}, Crumb{Label: "Auditoría", Href: vm.Audit}, Crumb{Label: title})
		return vm
	}
	o := s.orgBase(w, r, u, c, *at.org, at.role, "auditoria", title)
	vm.Page, vm.Org, vm.Audit = o.Page, &o, "/orgs/"+at.org.Slug+"/auditoria"
	return vm
}

// streamFail contesta a un error de las pantallas de lectura.
func (s *Server) streamFail(w http.ResponseWriter, r *http.Request, err error) {
	if accounts.KindOf(err) == accounts.KindNotFound {
		s.notFound(w, r)
		return
	}
	slog.Error("envío de la auditoría", "ruta", r.URL.Path, "error", err)
	s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los destinos", "Es un fallo nuestro; mira el registro del servidor.")
}

// streamID es el identificador de la dirección; si no vale, ya respondió.
func (s *Server) streamID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return id, false
	}
	return id, true
}

func (s *Server) streamList(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, at streamAt) {
	list, err := s.envio.List(r.Context(), at.sc)
	if err != nil {
		s.streamFail(w, r, err)
		return
	}
	vm := s.streamsVM(w, r, u, c, at)
	vm.Streams, vm.Kind = list, auditstream.KindHTTPS
	if r.URL.Query().Get("tipo") == auditstream.KindS3 {
		vm.Kind = auditstream.KindS3
	}
	s.render(w, r, http.StatusOK, auditStreamsPage(vm))
}

// streamPage pinta un destino; secret es la clave recién creada, si la hay.
func (s *Server) streamPage(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, at streamAt, id uuid.UUID, secret string) {
	st, err := s.envio.Get(r.Context(), at.sc, id)
	if err != nil {
		s.streamFail(w, r, err)
		return
	}
	vm := s.streamsVM(w, r, u, c, at)
	vm.Stream, vm.Secret = &st, secret
	s.render(w, r, http.StatusOK, auditStreamPage(vm))
}

func (s *Server) streamView(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, at streamAt) {
	if id, ok := s.streamID(w, r); ok {
		s.streamPage(w, r, u, c, at, id, "")
	}
}

func streamInput(r *http.Request) auditstream.Input {
	return auditstream.Input{Kind: formVal(r, "tipo"), Name: formVal(r, "nombre"), Format: formVal(r, "formato"), URL: formVal(r, "url"),
		Bucket: formVal(r, "cubo"), Region: formVal(r, "region"), Prefix: formVal(r, "prefijo"), AccessKeyID: formVal(r, "clave_id"),
		SecretKey: formVal(r, "s3_secreto"), Token: formVal(r, "token_destino"), DropToken: formVal(r, "quitar_token") == "si"}
}

func (s *Server) streamCreate(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, at streamAt) {
	if !s.formOrFail(w, r) {
		return
	}
	in := streamInput(r)
	st, signing, err := s.envio.Create(r.Context(), at.sc, c.Actor, c.IP, in)
	base := auditstream.Path(at.slug())
	switch {
	case err != nil:
		back := base
		if in.Kind == auditstream.KindS3 {
			back += "?tipo=" + auditstream.KindS3
		}
		s.finish(w, r, back, err, "")
	case signing != "":
		noStore(w)
		s.streamPage(w, r, u, c, at, st.ID, signing)
	default:
		s.finish(w, r, base+"/"+st.ID.String(), nil, "Destino añadido. Manda una prueba para comprobar que llega.")
	}
}

func (s *Server) streamUpdate(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller, at streamAt) {
	id, ok := s.streamID(w, r)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	_, err := s.envio.Update(r.Context(), at.sc, id, c.Actor, c.IP, streamInput(r))
	s.finish(w, r, auditstream.Path(at.slug())+"/"+id.String(), err, "Destino guardado.")
}

func (s *Server) streamState(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller, at streamAt) {
	id, ok := s.streamID(w, r)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	active := formVal(r, "activo") == "si"
	msg := "Destino apagado. Hasta que lo enciendas se guardan como mucho " + strconv.Itoa(auditstream.MaxQueued) + " eventos pendientes."
	if active {
		msg = "Destino encendido."
	}
	s.finish(w, r, auditstream.Path(at.slug())+"/"+id.String(), s.envio.SetActive(r.Context(), at.sc, id, c.Actor, c.IP, active), msg)
}

// resumedText dice con qué se reanudó, también lo que ya no se va a enviar.
func resumedText(x auditstream.Resumed) string {
	msg := "Envío reanudado. " + streamCount(x.Pending) + " por enviar."
	if x.Expired > 0 {
		msg += " El plan ya no deja consultar " + streamCount(x.Expired) + " anteriores al " + fecha(x.Before) + ": no se envían."
	}
	return msg
}

func (s *Server) streamResume(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller, at streamAt) {
	id, ok := s.streamID(w, r)
	if !ok {
		return
	}
	x, err := s.envio.Resume(r.Context(), at.sc, id, c.Actor, c.IP)
	msg := ""
	if err == nil {
		msg = resumedText(x)
	}
	s.finish(w, r, auditstream.Path(at.slug())+"/"+id.String(), err, msg)
}

func (s *Server) streamRotate(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, at streamAt) {
	id, ok := s.streamID(w, r)
	if !ok {
		return
	}
	signing, err := s.envio.Rotate(r.Context(), at.sc, id, c.Actor, c.IP)
	if err != nil {
		s.finish(w, r, auditstream.Path(at.slug())+"/"+id.String(), err, "")
		return
	}
	noStore(w)
	s.streamPage(w, r, u, c, at, id, signing)
}

func (s *Server) streamDelete(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller, at streamAt) {
	id, ok := s.streamID(w, r)
	if !ok {
		return
	}
	err := s.envio.Delete(r.Context(), at.sc, id, c.Actor, c.IP)
	to := auditstream.Path(at.slug())
	if err != nil {
		to += "/" + id.String()
	}
	s.finish(w, r, to, err, "Destino quitado.")
}

func (s *Server) streamTest(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller, at streamAt) {
	id, ok := s.streamID(w, r)
	if !ok {
		return
	}
	status, err := s.envio.Test(r.Context(), at.sc, id, c.Actor, at.slug(), c.IP)
	msg := ""
	if err == nil {
		msg = "El destino aceptó la prueba (respondió " + strconv.Itoa(status) + ")."
	} else if accounts.KindOf(err) == accounts.KindNotFound {
		s.notFound(w, r)
		return
	}
	s.finish(w, r, auditstream.Path(at.slug())+"/"+id.String(), err, msg)
}

// ---- textos de las pantallas ----

func streamCount(n int64) string {
	if n == 1 {
		return "1 evento"
	}
	return strconv.FormatInt(n, 10) + " eventos"
}

// streamWait dice un tiempo en la unidad que se lee de un vistazo.
func streamWait(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "menos de 1 min"
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h %d min", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%d días", int(d.Hours())/24)
}

// streamBacklog es la línea de lo pendiente.
func streamBacklog(st auditstream.Stream, now time.Time) string {
	if st.Pending == 0 {
		return "Nada por enviar"
	}
	return streamCount(st.Pending) + " por enviar, con " + streamWait(st.Lag(now)) + " de retraso"
}

// streamDroppedText dice lo que se descartó por pasar del máximo y cómo recuperarlo.
func streamDroppedText(st auditstream.Stream) string {
	msg := "Al pasar de " + strconv.Itoa(auditstream.MaxQueued) + " pendientes se descartó lo más antiguo: " + streamCount(st.Dropped)
	if st.DroppedFrom != nil && st.DroppedTo != nil {
		msg += " (del " + fecha(st.DroppedFrom.UTC()) + " al " + fecha(st.DroppedTo.UTC()) + ")"
	}
	return msg + ". Se recupera con la exportación de la auditoría."
}

// streamDroppedHref es la auditoría filtrada por las fechas de lo descartado, desde donde se exporta.
func streamDroppedHref(audit string, st auditstream.Stream) string {
	if st.DroppedFrom == nil || st.DroppedTo == nil {
		return audit
	}
	return audit + "?desde=" + st.DroppedFrom.UTC().Format(time.DateOnly) + "&hasta=" + st.DroppedTo.UTC().Format(time.DateOnly)
}

func streamWhen(t *time.Time) string {
	if t == nil {
		return "Todavía no"
	}
	return fechaHora(*t)
}

func streamKindLabel(st auditstream.Stream) string {
	if st.Kind == auditstream.KindS3 {
		return "Cubo S3"
	}
	return streamFormatLabel(st.Format)
}

func streamFormatLabel(f string) string {
	switch f {
	case auditstream.FormatSplunk:
		return "Splunk (HEC)"
	case auditstream.FormatDatadog:
		return "Datadog"
	}
	return "JSON por líneas"
}

func streamTarget(st auditstream.Stream) string {
	if st.Kind == auditstream.KindS3 {
		return st.URL + "/" + st.Bucket + "/" + st.Prefix
	}
	return st.URL
}

func streamFormatHint(f string) string {
	switch f {
	case auditstream.FormatSplunk:
		return "La dirección es la del HTTP Event Collector, terminada en /services/collector/event."
	case auditstream.FormatDatadog:
		return "La dirección es el intake de logs de tu sitio, terminada en /api/v2/logs."
	}
	return "Un hecho por línea, para tu propio receptor."
}

// streamValue es el valor de un campo al cambiar un destino; vacío al dar de alta.
func streamValue(st *auditstream.Stream, field string) string {
	if st == nil {
		return ""
	}
	switch field {
	case "url":
		return st.URL
	case "cubo":
		return st.Bucket
	case "region":
		return st.Region
	case "prefijo":
		return st.Prefix
	case "clave_id":
		return st.AccessKeyID
	}
	return ""
}

func streamFormatChecked(st *auditstream.Stream, f string) bool {
	if st == nil {
		return f == auditstream.FormatJSONL
	}
	return st.Format == f
}
