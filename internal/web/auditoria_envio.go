package web

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/auditstream"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vadmin"
	"jighub/internal/web/vistas/vbase"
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
	Org  *store.Organization `json:"-"` // nil: la instalación
	role authz.Role
}

func (at streamAt) Slug() string {
	if at.Org == nil {
		return ""
	}
	return at.Org.Slug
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
			s.fail(w, r, http.StatusForbidden, textos.OrgAStreamOwners.T(r.Context()), textos.OrgAStreamOwnersWhy.T(r.Context()))
			return
		}
		h(w, r, u, c, streamAt{sc: auditstream.Scope{Org: org.ID}, Org: &org, role: role})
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
		}
		routes := []route{
			{"GET", "", s.streamList},
			{"POST", "", s.streamCreate},
			{"GET", "/{id}", s.streamView},
			{"POST", "/{id}", s.streamUpdate},
			{"POST", "/{id}/estado", s.streamState},
			{"POST", "/{id}/reanudar", s.streamResume},
			{"POST", "/{id}/secreto", s.streamRotate},
			{"POST", "/{id}/borrar", s.streamDelete},
			{"POST", "/{id}/prueba", s.streamTest},
		}
		for _, rt := range routes {
			perm := authz.OrgAudit
			if rt.method == "POST" {
				perm = authz.OrgSettings
			}
			org, adm := s.orgStreams(perm, rt.h), instanceStreams(rt.h)
			g.HandleFunc(rt.method+" /orgs/{org}/auditoria/envio"+rt.path, s.acct(org))
			g.HandleFunc(rt.method+" /admin/auditoria/envio"+rt.path, s.adminOnly(adm))
		}
	})
	for k, v := range map[string]idioma.Texto{
		auditstream.ActionCreated: textos.OrgAActCreated,
		auditstream.ActionUpdated: textos.OrgAActUpdated,
		auditstream.ActionSecret:  textos.OrgAActSecret,
		auditstream.ActionOn:      textos.OrgAActOn,
		auditstream.ActionOff:     textos.OrgAActOff,
		auditstream.ActionResumed: textos.OrgAActResumed,
		auditstream.ActionPaused:  textos.OrgAActPaused,
		auditstream.ActionTested:  textos.OrgAActTested,
		auditstream.ActionDeleted: textos.OrgAActDeleted,
		auditstream.ActionDropped: textos.OrgAActDropped,
	} {
		vbase.AuditText(k, v)
	}
	auditKindTexts["audit_stream"] = textos.OrgAKindDestination
	auditKinds["audit_stream"] = textos.OrgAKindDestination.En(idioma.ES)
}

func (s *Server) streamsVM(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, at streamAt) vadmin.AuditStreamsVM {
	vm := vadmin.AuditStreamsVM{Base: auditstream.Path(at.Slug()), Now: time.Now(), Private: s.privateHooks()}
	ctx := r.Context()
	title := textos.OrgAStream.T(ctx)
	if at.Org == nil {
		vm.Audit = "/admin/auditoria"
		vm.Page = s.pageFor(w, r, u, textos.OrgAStreamInstall.T(ctx), "admin", vbase.Crumb{Label: textos.OrgAAdmin.T(ctx), Href: "/admin"}, vbase.Crumb{Label: textos.OrgAAuditLog.T(ctx), Href: vm.Audit}, vbase.Crumb{Label: title})
		return vm
	}
	o := s.orgBase(w, r, u, c, *at.Org, at.role, "auditoria", title)
	vm.Page, vm.Org, vm.Audit = o.Page, &o, "/orgs/"+at.Org.Slug+"/auditoria"
	return vm
}

// streamFail contesta a un error de las pantallas de lectura.
func (s *Server) streamFail(w http.ResponseWriter, r *http.Request, err error) {
	if accounts.KindOf(err) == accounts.KindNotFound {
		s.notFound(w, r)
		return
	}
	slog.Error("envío de la auditoría", "ruta", r.URL.Path, "error", err)
	s.fail(w, r, http.StatusInternalServerError, textos.OrgAStreamUnread.T(r.Context()), textos.OrgAOurFault.T(r.Context()))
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
	s.render(w, r, http.StatusOK, vadmin.AuditStreamsPage(vm))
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
	s.render(w, r, http.StatusOK, vadmin.AuditStreamPage(vm))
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
	base := auditstream.Path(at.Slug())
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
		s.finish(w, r, base+"/"+st.ID.String(), nil, textos.OrgADestAdded.T(r.Context()))
	}
}

func (s *Server) streamUpdate(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller, at streamAt) {
	id, ok := s.streamID(w, r)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	_, err := s.envio.Update(r.Context(), at.sc, id, c.Actor, c.IP, streamInput(r))
	s.finish(w, r, auditstream.Path(at.Slug())+"/"+id.String(), err, textos.OrgADestSaved.T(r.Context()))
}

func (s *Server) streamState(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller, at streamAt) {
	id, ok := s.streamID(w, r)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	active := formVal(r, "activo") == "si"
	msg := textos.OrgADestOff.T(r.Context(), vadmin.AdminNum(r.Context(), auditstream.MaxQueued))
	if active {
		msg = textos.OrgADestOn.T(r.Context())
	}
	s.finish(w, r, auditstream.Path(at.Slug())+"/"+id.String(), s.envio.SetActive(r.Context(), at.sc, id, c.Actor, c.IP, active), msg)
}

// resumedText dice con qué se reanudó, también lo que ya no se va a enviar.
func resumedText(ctx context.Context, x auditstream.Resumed) string {
	msg := textos.OrgAResumed.T(ctx, vadmin.StreamCount(ctx, x.Pending))
	if x.Expired > 0 {
		before := vbase.Fecha(x.Before)
		if idioma.Actual(ctx) != idioma.ES {
			before = idioma.Dia(ctx, x.Before.Local())
		}
		msg += " " + textos.OrgAResumedOld.T(ctx, vadmin.StreamCount(ctx, x.Expired), before)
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
		msg = resumedText(r.Context(), x)
	}
	s.finish(w, r, auditstream.Path(at.Slug())+"/"+id.String(), err, msg)
}

func (s *Server) streamRotate(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, at streamAt) {
	id, ok := s.streamID(w, r)
	if !ok {
		return
	}
	signing, err := s.envio.Rotate(r.Context(), at.sc, id, c.Actor, c.IP)
	if err != nil {
		s.finish(w, r, auditstream.Path(at.Slug())+"/"+id.String(), err, "")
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
	to := auditstream.Path(at.Slug())
	if err != nil {
		to += "/" + id.String()
	}
	s.finish(w, r, to, err, textos.OrgADestRemoved.T(r.Context()))
}

func (s *Server) streamTest(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller, at streamAt) {
	id, ok := s.streamID(w, r)
	if !ok {
		return
	}
	status, err := s.envio.Test(r.Context(), at.sc, id, c.Actor, at.Slug(), c.IP)
	msg := ""
	if err == nil {
		msg = textos.OrgADestTested.T(r.Context(), status)
	} else if accounts.KindOf(err) == accounts.KindNotFound {
		s.notFound(w, r)
		return
	}
	s.finish(w, r, auditstream.Path(at.Slug())+"/"+id.String(), err, msg)
}

// ---- textos de las pantallas ----
