package web

// Los registros de paquetes: lo que hablan npm (/registry/npm/), curl (/registry/generic/), cargo (/registry/cargo/), pip y
// twine (/registry/pypi/) y docker (/v2/, donde él lo busca). Solo se entra con token (o sin nada, para lo público): la cookie de la web no vale aquí, así que no hay CSRF que frenar. Quien no puede ver un paquete
// recibe exactamente lo mismo que si no existiera.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/nombres"
	"jighub/internal/packages"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/subidas"
	"jighub/internal/textos"
	"jighub/internal/tope"
)

const (
	registryPrefix     = "/registry/"
	npmRegistryPath    = "/registry/npm/"
	genericPrefix      = "/registry/generic/"
	cargoPrefix        = "/registry/cargo/"
	pypiPrefix         = "/registry/pypi/"
	ociPrefix          = "/v2/"
	ociAnonymous       = "anonimo"                       // el «token» que /v2/token da a quien no trae ninguno
	npmBodyLimit       = packages.MaxNPMFile*4/3 + 4<<20 // el .tgz en base64 y el resto del documento
	genericBodyLimit   = packages.MaxGenericFile + 1<<10
	packumentMemory    = 48 << 20 // manifiestos (8 MiB) leídos, unidos y serializados
	maxPackumentUpload = 16 << 20
)

// registryBodyLimit es el tope del cuerpo de una escritura en los registros (seguridad.go).
func registryBodyLimit(path string) int64 {
	switch {
	case strings.HasPrefix(path, genericPrefix):
		return genericBodyLimit
	case strings.HasPrefix(path, cargoPrefix):
		return cargoBodyLimit(path)
	case strings.HasPrefix(path, pypiPrefix):
		return pypiBodyLimit(path)
	case strings.HasPrefix(path, ociPrefix):
		return ociBodyLimit(path)
	}
	return npmBodyLimit
}

// registryPath dice si la dirección es de un registro: sus propias credenciales, su forma de error y sin cookie.
func registryPath(p string) bool {
	return strings.HasPrefix(p, registryPrefix) || p == "/v2" || strings.HasPrefix(p, ociPrefix)
}

// registryFormat es el formato que habla la dirección de un registro.
func registryFormat(p string) string {
	switch {
	case strings.HasPrefix(p, npmRegistryPath):
		return packages.NPM
	case strings.HasPrefix(p, genericPrefix):
		return packages.Generic
	case strings.HasPrefix(p, cargoPrefix):
		return packages.Cargo
	case strings.HasPrefix(p, pypiPrefix):
		return packages.PyPI
	case strings.HasPrefix(p, ociPrefix):
		return packages.OCI
	}
	return ""
}

// registryOrg es la organización que nombra una dirección de los registros, para fijarla en la seguridad por filas (rls.go).
func registryOrg(p string) string {
	if rest, ok := strings.CutPrefix(p, ociPrefix); ok {
		org, _, more := strings.Cut(rest, "/")
		if !more {
			return ""
		}
		return org
	}
	segs := strings.Split(strings.TrimPrefix(p, registryPrefix), "/")
	if len(segs) < 2 {
		return ""
	}
	if segs[0] == "generic" || segs[0] == "cargo" || segs[0] == "pypi" {
		return segs[1]
	}
	for _, s := range segs[1:] {
		if org, ok := strings.CutPrefix(s, "@"); ok {
			return org
		}
	}
	return ""
}

// regCall es una petición a un registro ya identificada.
type regCall struct {
	actor authz.Actor
	r     *http.Request // con el actor en el contexto, para la auditoría
}

func (s *Server) registerRegistro(g *http.ServeMux) {
	g.HandleFunc(registryPrefix, s.registry)
	g.HandleFunc(ociPrefix, s.registry)
}

func (s *Server) registry(w http.ResponseWriter, r *http.Request) {
	npm := strings.HasPrefix(r.URL.Path, npmRegistryPath)
	c, ok := s.registryCaller(w, r)
	if !ok {
		return
	}
	path := c.r.URL.Path
	switch {
	case npm:
		s.npmRoute(w, c, strings.TrimPrefix(path, npmRegistryPath))
	case strings.HasPrefix(path, genericPrefix):
		s.genericRoute(w, c, strings.TrimPrefix(path, genericPrefix))
	case strings.HasPrefix(path, cargoPrefix):
		s.cargoRoute(w, c, strings.TrimPrefix(path, cargoPrefix))
	case strings.HasPrefix(path, pypiPrefix):
		s.pypiRoute(w, c, strings.TrimPrefix(path, pypiPrefix))
	case strings.HasPrefix(path, ociPrefix):
		s.ociRoute(w, c, strings.TrimPrefix(path, ociPrefix))
	default:
		regError(w, packages.ErrNotFound)
	}
}

// registryCaller identifica por el token. Un token roto es 401, nunca «anónimo».
func (s *Server) registryCaller(w http.ResponseWriter, r *http.Request) (regCall, bool) {
	actor := authz.Anonymous()
	h := r.Header.Get("Authorization")
	raw, known := regToken(r.URL.Path, h)
	refuse := regError
	if strings.HasPrefix(r.URL.Path, pypiPrefix) && r.Method == http.MethodPost {
		refuse = pypiError // de un JSON, uv al subir solo enseña `code`
	}
	if strings.HasPrefix(r.URL.Path, ociPrefix) {
		refuse = ociFail
	}
	if h != "" && !(known && raw == ociAnonymous && strings.HasPrefix(r.URL.Path, ociPrefix)) {
		var err error = errors.New("credencial no admitida") // idioma: no (protocolo del registro: lo recibe el cliente de paquetes)
		if known {
			if strings.Count(raw, ".") == 2 { // el de un trabajo de CI (tokens/ci_paquetes.go); los demás no llevan puntos
				actor, err = s.exch.PackageActor(r.Context(), raw)
				authz.Identify(r.Context(), actor.ID)
			} else {
				pr, e := s.tokens.Authenticate(r.Context(), raw, clientIP(r))
				actor, err = pr.Actor, e
			}
		}
		if err == nil {
			tope.Proven(r.Context(), tope.ByHeader, actor.ID.String())
		} else {
			tope.Refused(r.Context(), tope.ByHeader)
			if retry, allowed := s.api.BadToken(clientIP(r)); !allowed {
				tope.SetRetryAfter(w.Header(), retry)
				refuse(w, &packages.Error{Status: http.StatusTooManyRequests, Msg: "Demasiados tokens no válidos desde tu dirección; espera " + tope.Wait(retry) + "."}) // idioma: no (protocolo del registro: lo recibe el cliente de paquetes)
				return regCall{}, false
			}
			s.regChallenge(w, r)
			msg := "El token no es válido, venció o se revocó. El de CI dura minutos: canjéalo justo antes de usarlo. Si es personal o de agente, pide otro a una persona." // idioma: no (protocolo del registro: lo recibe el cliente de paquetes)
			if !known {
				msg = "El registro solo admite «Authorization: Bearer <token>»: en npm usa _authToken, no _auth ni usuario y contraseña." // idioma: no (protocolo del registro: lo recibe el cliente de paquetes)
			}
			refuse(w, &packages.Error{Status: http.StatusUnauthorized, Msg: msg})
			return regCall{}, false
		}
	}
	// Publicar o cambiar algo con un token sin autorizar con SSO se corta por la organización, antes de buscar nada.
	if r.Method != http.MethodGet && r.Method != http.MethodHead && actor.Token != nil {
		if org, err := s.q.GetOrgBySlug(r.Context(), registryOrg(r.URL.Path)); err == nil {
			shut, err := s.authz.SSOShutsToken(r.Context(), actor, org.ID)
			if err == nil && shut {
				err = s.registrySSOError(org.Slug)
			}
			if err != nil {
				refuse(w, err)
				return regCall{}, false
			}
		}
	}
	ctx := authz.WithActor(r.Context(), func() authz.Actor { return actor })
	return regCall{actor: actor, r: r.WithContext(ctx)}, true
}

func (s *Server) registrySSOError(org string) error {
	return &packages.Error{Status: http.StatusForbidden, Msg: "La organización exige inicio de sesión único (SSO) y este token no está autorizado. Autorízalo en " + // idioma: no (protocolo del registro: lo recibe el cliente de paquetes)
		strings.TrimRight(s.cfg.BaseURL, "/") + "/orgs/" + org + "/autorizaciones."}
}

// regToken saca el token de la cabecera como lo manda cada herramienta: Bearer en todas; cargo lo manda suelto; pip, twine
// y docker como contraseña de Basic. false: esa forma no se admite ahí.
func regToken(path, header string) (string, bool) {
	scheme, rest, spaced := strings.Cut(header, " ")
	switch {
	case spaced && strings.EqualFold(scheme, "Bearer"):
		return strings.TrimSpace(rest), true
	case spaced && strings.EqualFold(scheme, "Basic") && (strings.HasPrefix(path, pypiPrefix) || strings.HasPrefix(path, ociPrefix)):
		plain, err := base64.StdEncoding.DecodeString(strings.TrimSpace(rest))
		if err != nil {
			return "", false
		}
		_, pass, ok := strings.Cut(string(plain), ":")
		return strings.TrimSpace(pass), ok
	case !spaced && header != "" && strings.HasPrefix(path, cargoPrefix):
		return header, true
	}
	return "", false
}

// regChallenge dice cómo identificarse, en la forma que entiende cada herramienta. Va en todo 401.
func (s *Server) regChallenge(w http.ResponseWriter, r *http.Request) {
	v := `Bearer realm="jighub"`
	switch {
	case strings.HasPrefix(r.URL.Path, ociPrefix):
		v = `Bearer realm="` + strings.TrimRight(s.cfg.BaseURL, "/") + ociPrefix + `token",service="jighub"`
	case strings.HasPrefix(r.URL.Path, pypiPrefix):
		v = `Basic realm="jighub"`
	}
	w.Header().Set("WWW-Authenticate", v)
}

// regError contesta como lo entiende npm (`error`) y cualquier programa.
func regError(w http.ResponseWriter, err error) {
	status, code, msg := packages.Classify(err)
	if status == http.StatusInternalServerError {
		slog.Error("paquetes: fallo en el registro", "error", err)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	// `error` lo lee npm; `errors[].detail`, cargo; `errors[].code` y `message`, docker.
	_ = json.NewEncoder(w).Encode(map[string]any{"error": msg, "code": code,
		"errors": []map[string]string{{"code": ociCode(status, code), "message": msg, "detail": msg}}})
}

// ociCode es el código del protocolo de contenedores que corresponde a un fallo común.
func ociCode(status int, code string) string {
	switch {
	case status == http.StatusUnauthorized:
		return "UNAUTHORIZED"
	case status == http.StatusForbidden:
		return "DENIED"
	case status == http.StatusNotFound:
		return "NAME_UNKNOWN"
	case status == http.StatusTooManyRequests:
		return "TOOMANYREQUESTS"
	case status == http.StatusRequestEntityTooLarge:
		return "SIZE_INVALID"
	case code == "invalid_name":
		return "NAME_INVALID"
	case status == http.StatusMethodNotAllowed:
		return "UNSUPPORTED"
	case status < http.StatusInternalServerError:
		return "DENIED" // un «no» firme: con UNKNOWN los clientes lo reintentan
	}
	return "UNKNOWN"
}

// regRefuse es el «no» de antes de atender (tope de peticiones o de tamaño) con la forma del registro.
func regRefuse(w http.ResponseWriter, status int, msg string) {
	code := ""
	if status == http.StatusRequestEntityTooLarge {
		code = "too_large"
	}
	regError(w, &packages.Error{Status: status, Code: code, Msg: msg})
}

func regJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

const needToken = "Para publicar hace falta un token con package.publish: en npm va en .npmrc (//servidor" + npmRegistryPath + // idioma: no (protocolo del registro: lo recibe el cliente de paquetes)
	":_authToken=${JIGHUB_TOKEN}); con curl, en la cabecera «Authorization: Bearer $JIGHUB_TOKEN»." // idioma: no (protocolo del registro: lo recibe el cliente de paquetes)

// notSeen dice, a quien no trae token, que lo privado lo pide: lo mismo exista o no.
func notSeen(actor authz.Actor, err error) error {
	if actor.IsAnonymous() && errors.Is(err, packages.ErrNotFound) {
		return &packages.Error{Status: http.StatusNotFound, Code: "not_found", Msg: "No existe ese paquete, o es privado y falta el token (en npm, _authToken en .npmrc; con curl, «Authorization: Bearer»)."} // idioma: no (protocolo del registro: lo recibe el cliente de paquetes)
	}
	return err
}

// noPublishThere es el «no» a publicar donde no se ve nada: igual exista o no, y con lo que hay que revisar.
func noPublishThere(where string) error {
	return &packages.Error{Status: http.StatusNotFound, Code: "not_found", Msg: "No puedes publicar en «" + where + // idioma: no (protocolo del registro: lo recibe el cliente de paquetes)
		"»: o no existe aquí, o este token no llega. Revisa el nombre y usa un token con package.publish («Publicar y retirar paquetes») para ese proyecto; si no tienes uno, pídeselo a una persona."} // idioma: no (protocolo del registro: lo recibe el cliente de paquetes)
}

// badNPMPut explica una escritura de npm que no puede ser de ningún paquete. Es solo sintaxis: no dice nada de lo que hay.
func badNPMPut(rest string, segs []string) error {
	if strings.HasPrefix(rest, "-/") {
		return &packages.Error{Status: http.StatusNotFound, Code: "not_found", Msg: "Este registro no tiene cuentas: en vez de `npm login`, pon el token en .npmrc (//servidor" + // idioma: no (protocolo del registro: lo recibe el cliente de paquetes)
			npmRegistryPath + ":_authToken=${JIGHUB_TOKEN})."}
	}
	if len(segs) < 2 || !strings.HasPrefix(segs[0], "@") || !packages.ValidName(packages.NPM, segs[1]) {
		return &packages.Error{Status: http.StatusUnprocessableEntity, Code: "invalid_name", Msg: "Ese nombre de paquete no vale: es @organización/nombre, con minúsculas, números y . _ -, " + // idioma: no (protocolo del registro: lo recibe el cliente de paquetes)
			"que empiece por letra o número, sin «..» y de hasta 128. Cambia «name» en package.json."} // idioma: no (protocolo del registro: lo recibe el cliente de paquetes)
	}
	return nil
}

// ---------- quién puede ----------

// pkgFound es un paquete que quien pide puede leer.
type pkgFound struct {
	Org store.Organization `json:"-"`
	p   store.Project
	pkg packages.Package
}

// visiblePackage busca un paquete legible. Cualquier motivo para no verlo (no hay organización, paquete o permiso, o el
// proyecto está en duda) es el mismo ErrNotFound.
func (s *Server) visiblePackage(ctx context.Context, actor authz.Actor, orgSlug, format, name string) (pkgFound, error) {
	var out pkgFound
	var err error
	if out.Org, err = s.q.GetOrgBySlug(ctx, orgSlug); err != nil {
		return out, packages.ErrNotFound
	}
	// Sin autorizar con SSO, lo que no se ve contesta lo mismo exista o no: se decide por la organización.
	shut, err := s.authz.SSOShutsToken(ctx, actor, out.Org.ID)
	if err != nil {
		return out, err
	}
	missing := func(err error) error {
		if shut && errors.Is(err, packages.ErrNotFound) {
			return s.registrySSOError(out.Org.Slug)
		}
		return err
	}
	if out.pkg, err = s.pkgs.Get(ctx, out.Org.ID, format, name); err != nil {
		return out, missing(err)
	}
	if out.p, err = s.q.GetProjectByID(ctx, out.pkg.ProjectID); err != nil {
		return out, err
	}
	if out.p.JigdDoubtMs != nil || !s.authz.Can(ctx, actor, authz.PackageRead, authz.ProjectRes(out.p)) {
		return out, missing(packages.ErrNotFound)
	}
	return out, s.notSuspended(ctx, out.p)
}

// notSuspended va después de comprobar el permiso: solo lo sabe quien ya podía ver el proyecto.
func (s *Server) notSuspended(ctx context.Context, p store.Project) error {
	closed, err := s.pkgs.Suspended(ctx, p)
	if err == nil && closed {
		return packages.ErrSuspended
	}
	return err
}

// mayPublish dice si quien pide puede publicar en ese proyecto ahora. Quien no lo puede leer recibe «no existe».
func (s *Server) mayPublish(ctx context.Context, actor authz.Actor, p store.Project) (store.User, error) {
	res := authz.ProjectRes(p)
	if actor.IsAnonymous() {
		return store.User{}, &packages.Error{Status: http.StatusUnauthorized, Msg: needToken}
	}
	if !s.authz.Can(ctx, actor, authz.PackagePublish, res) {
		if !s.authz.Can(ctx, actor, authz.PackageRead, res) {
			return store.User{}, packages.ErrNotFound
		}
		return store.User{}, textos.EntregaAConTexto(&packages.Error{Status: http.StatusForbidden, Msg: textos.EntregaEPkgNoPublica.En(idioma.ES)}, textos.EntregaEPkgNoPublica)
	}
	forbidden := func(msg string) error { return &packages.Error{Status: http.StatusForbidden, Msg: msg} }
	// say es forbidden de un texto del catálogo: la web lo traduce; los clientes reciben el español.
	say := func(t idioma.Texto) error { return textos.EntregaAConTexto(forbidden(t.En(idioma.ES)), t) }
	if p.JigdDoubtMs != nil {
		return store.User{}, say(textos.EntregaEPkgDecideDueno)
	}
	if p.ArchivedAt.Valid {
		return store.User{}, say(textos.EntregaEPkgArchivado)
	}
	if err := s.notSuspended(ctx, p); err != nil {
		if errors.Is(err, packages.ErrSuspended) {
			err = textos.EntregaAConTexto(err, textos.EntregaEPkgCerrado)
		}
		return store.User{}, err
	}
	u, err := s.q.GetUser(ctx, actor.ID)
	if err != nil {
		return u, err
	}
	if s.com.AgentReach(ctx, u, p.OrgID) != nil {
		return u, packages.ErrNotFound
	}
	if blocked, err := s.com.BlockedInProject(ctx, p.ID, u); err != nil {
		return u, err
	} else if blocked {
		return u, say(textos.EntregaEPkgLimitado)
	}
	if err := s.com.CheckOrgBlock(ctx, p, u); err != nil {
		return u, textos.EntregaAConFrase(forbidden(err.Error()), func(ctx context.Context) string { return textos.EntregaAMensaje(ctx, err) })
	}
	return u, nil
}

// publishesSomewhere dice si en la organización hay algún proyecto donde publicar: se mira antes de recibir nada.
func (s *Server) publishesSomewhere(ctx context.Context, actor authz.Actor, org uuid.UUID) bool {
	// No VisibleProjects: con un token pide `project.read`, y el de publicar no tiene por qué llevarlo.
	projects, err := s.q.ListProjects(ctx, org)
	if err != nil {
		return false
	}
	for _, p := range projects {
		if s.authz.Can(ctx, actor, authz.PackagePublish, authz.ProjectRes(p)) {
			return true
		}
	}
	return false
}

// mayRetract: retirar borra para siempre, así que además de publicar hay que mantener el proyecto.
func (s *Server) mayRetract(ctx context.Context, actor authz.Actor, p store.Project) error {
	if _, err := s.mayPublish(ctx, actor, p); err != nil {
		return err
	}
	role, err := s.authz.ProjectRole(ctx, actor, authz.ProjectRes(p))
	if err != nil {
		return err
	}
	if !role.AtLeast(authz.RoleMaintainer) {
		return textos.EntregaAConTexto(&packages.Error{Status: http.StatusForbidden, Msg: textos.EntregaEPkgRetiraMantiene.En(idioma.ES)}, textos.EntregaEPkgRetiraMantiene)
	}
	return nil
}

// tipOf es la punta del tronco del proyecto, para la versión que no dice de qué @N salió.
func (s *Server) tipOf(ctx context.Context, p store.Project) (uint64, error) {
	st, err := s.loadStatus(ctx, p)
	if err != nil {
		return 0, &packages.Error{Status: http.StatusBadGateway, Msg: "jig no responde y no se pudo saber la punta del tronco: inténtalo de nuevo, o di el @N."} // idioma: no (protocolo del registro: lo recibe el cliente de paquetes)
	}
	return st.Tip, nil
}

// sourceTx es de qué @N sale: el declarado, que tiene que existir, o la punta.
func (s *Server) sourceTx(ctx context.Context, p store.Project, declared uint64, has bool) (uint64, error) {
	tip, err := s.tipOf(ctx, p)
	if err != nil {
		return 0, err
	}
	if !has {
		return tip, nil
	}
	if declared < 1 || declared > tip {
		return 0, &packages.Error{Status: http.StatusUnprocessableEntity, Code: "invalid", Msg: "Ese @N no existe en el tronco del proyecto."} // idioma: no (protocolo del registro: lo recibe el cliente de paquetes)
	}
	return declared, nil
}

// receive aparta el puesto de subida y deja el cuerpo con ritmo mínimo y plazo.
func receive(w http.ResponseWriter, c regCall, max int64) (io.Reader, func(), error) {
	leave, ok := subidas.Cuentas.Entrar(c.actor.ID.String())
	if !ok {
		w.Header().Set("Retry-After", "10")
		return nil, nil, &packages.Error{Status: http.StatusTooManyRequests, Msg: subidas.Full}
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(uploadReadTime + writeBudget))
	return paced(w, http.MaxBytesReader(w, c.r.Body, max)), leave, nil
}

func (s *Server) serveFile(w http.ResponseWriter, r *http.Request, v packages.Version) {
	f, err := s.pkgs.Open(v)
	if err != nil {
		regError(w, err)
		return
	}
	defer f.Close()
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", descargaDisposition(v.File.Name))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cache-Control", "private, no-cache")
	h.Set("ETag", `"`+v.File.SHA256+`"`)
	h.Set("X-Checksum-Sha256", v.File.SHA256)
	if countsAsDownload(r) && r.Header.Get("If-None-Match") != h.Get("ETag") {
		s.pkgs.CountDownload(r.Context(), v.ID)
	}
	http.ServeContent(w, r, "", v.Published, f)
}

// ---------- npm ----------

func (s *Server) npmRoute(w http.ResponseWriter, c regCall, rest string) {
	r, ctx := c.r, c.r.Context()
	read := r.Method == http.MethodGet || r.Method == http.MethodHead
	switch {
	case rest == "-/ping" && read:
		regJSON(w, http.StatusOK, map[string]any{})
		return
	case rest == "-/whoami" && read:
		if c.actor.IsAnonymous() {
			regError(w, &packages.Error{Status: http.StatusUnauthorized, Msg: "Falta el token."}) // idioma: no (protocolo del registro: lo recibe el cliente de paquetes)
			return
		}
		regJSON(w, http.StatusOK, map[string]string{"username": c.actor.Handle})
		return
	}
	tags := false
	if t, ok := strings.CutPrefix(rest, "-/package/"); ok {
		rest, tags = t, true
	}
	segs := strings.Split(rest, "/")
	if r.Method == http.MethodPut && !tags {
		if err := badNPMPut(rest, segs); err != nil {
			regError(w, err)
			return
		}
	}
	if len(segs) < 2 {
		regError(w, packages.ErrNotFound)
		return
	}
	org, scoped := strings.CutPrefix(segs[0], "@")
	name := segs[1]
	if !scoped || !packages.ValidName(packages.NPM, name) {
		regError(w, packages.ErrNotFound)
		return
	}
	tail := segs[2:]
	if tags {
		s.npmTags(w, c, org, name, tail)
		return
	}
	switch {
	case len(tail) == 0 && r.Method == http.MethodPut:
		s.npmPublish(w, c, org, name)
		return
	case len(tail) == 2 && tail[0] == "-rev" && r.Method == http.MethodPut:
		s.npmUnpublish(w, c, org, name, tail[1])
		return
	}
	found, err := s.visiblePackage(ctx, c.actor, org, packages.NPM, name)
	if err != nil {
		regError(w, notSeen(c.actor, err))
		return
	}
	vs, err := s.pkgs.Versions(ctx, found.pkg.ID)
	if err != nil {
		regError(w, err)
		return
	}
	tarball := func(file string) (packages.Version, bool) {
		v, ok := strings.CutPrefix(file, name+"-")
		v, tgz := strings.CutSuffix(v, ".tgz")
		if !ok || !tgz {
			return packages.Version{}, false
		}
		return packages.Find(vs, v)
	}
	switch {
	case len(tail) == 0 && read:
		s.npmPackument(w, c, found)
	case len(tail) == 2 && tail[0] == "-" && read:
		v, ok := tarball(tail[1])
		if !ok {
			regError(w, packages.ErrNotFound)
			return
		}
		s.serveFile(w, r, v)
	case len(tail) == 4 && tail[0] == "-" && tail[2] == "-rev" && r.Method == http.MethodDelete:
		// Tras quitar la versión del documento, npm borra su archivo: si ya está retirada, está hecho.
		v, ok := tarball(tail[1])
		if !ok {
			regError(w, packages.ErrNotFound)
			return
		}
		if err := s.mayRetract(ctx, c.actor, found.p); err != nil {
			regError(w, err)
			return
		}
		if v.Retracted.IsZero() {
			if err := s.pkgs.Retract(ctx, found.p, found.pkg, v.Version, c.actor); err != nil {
				regError(w, err)
				return
			}
		}
		regJSON(w, http.StatusOK, map[string]bool{"ok": true})
	case len(tail) == 2 && tail[0] == "-rev" && r.Method == http.MethodDelete: // npm unpublish --force: todo el paquete
		if err := s.mayRetract(ctx, c.actor, found.p); err != nil {
			regError(w, err)
			return
		}
		for _, v := range vs {
			if v.Retracted.IsZero() {
				if err := s.pkgs.Retract(ctx, found.p, found.pkg, v.Version, c.actor); err != nil {
					regError(w, err)
					return
				}
			}
		}
		regJSON(w, http.StatusOK, map[string]bool{"ok": true})
	default:
		regError(w, packages.ErrNotFound)
	}
}

func (s *Server) npmURL(org string, name string) string {
	return strings.TrimRight(s.cfg.BaseURL, "/") + npmRegistryPath + "@" + org + "/" + name
}

// npmPackument es el índice del paquete que lee npm.
func (s *Server) npmPackument(w http.ResponseWriter, c regCall, found pkgFound) {
	ctx := c.r.Context()
	size, err := s.pkgs.PackumentSize(ctx, found.pkg.ID)
	if err != nil {
		regError(w, err)
		return
	}
	// El hueco del visitante, antes de apartar: quien espera no retiene memoria.
	slot, err := rawSlot(ctx, size)
	if err != nil {
		regError(w, err)
		return
	}
	defer slot()
	ctx, release, err := tope.Heavy.Reserve(ctx, packumentWeight(size))
	if err != nil {
		regError(w, err)
		return
	}
	defer release()
	body, err := s.packument(ctx, found)
	if err != nil {
		regError(w, err)
		return
	}
	// Queda apartado lo que sigue en memoria hasta que el cliente lo lea: el índice y la copia de comprimirlo.
	tope.Heavy.Yield(ctx, 2*int64(len(body)))
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(writeBudget))
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	_, _ = w.Write(body)
}

// packumentWeight: los manifiestos se leen, se unen y se serializan, unas seis veces lo que ocupan guardados.
func packumentWeight(size int64) int64 { return capped(min(1<<20+6*size, packumentMemory)) }

// packument arma el índice ya serializado. Los manifiestos no se descodifican: uno hecho de objetos vacíos ocuparía veinte
// veces más como mapas que como texto.
func (s *Server) packument(ctx context.Context, found pkgFound) ([]byte, error) {
	vs, err := s.pkgs.VersionsWithManifest(ctx, found.pkg.ID)
	if err != nil {
		return nil, err
	}
	readme, err := s.pkgs.Readme(ctx, found.pkg.ID)
	if err != nil {
		return nil, err
	}
	full := "@" + found.Org.Slug + "/" + found.pkg.Name
	versions, times, tags := map[string]json.RawMessage{}, map[string]string{}, map[string]string{}
	for _, v := range vs {
		if !v.Retracted.IsZero() || v.File == nil {
			continue
		}
		m := map[string]any{
			"name": full, "version": v.Version, "_id": full + "@" + v.Version,
			"dist": map[string]string{
				"tarball": s.npmURL(found.Org.Slug, found.pkg.Name) + "/-/" + url.PathEscape(v.File.Name),
				"shasum":  v.File.SHA1, "integrity": "sha512-" + v.File.SHA512,
			},
			"jighub": map[string]any{"project": found.Org.Slug + "/" + found.p.Slug, "tx": v.Tx},
		}
		if !v.Trashed.IsZero() { // npm no la elige de nuevas si hay otra, y quien ya la usa la sigue instalando
			m["deprecated"] = "Esta versión está en la papelera del proyecto." // idioma: no (protocolo del registro: lo recibe el cliente de paquetes)
		}
		head, err := json.Marshal(m)
		if err != nil {
			return nil, err
		}
		// Dos objetos en uno: el manifiesto llega sin esas claves.
		if rest := bytes.TrimSpace(v.Manifest); len(rest) > 2 && rest[0] == '{' {
			head = append(append(head[:len(head)-1], ','), rest[1:]...)
		}
		versions[v.Version] = head
		times[v.Version] = v.Published.UTC().Format(time.RFC3339)
		for _, t := range v.Tags {
			tags[t] = v.Version
		}
	}
	if len(versions) == 0 {
		return nil, packages.ErrNotFound
	}
	times["created"], times["modified"] = found.pkg.Created.UTC().Format(time.RFC3339), found.pkg.Updated.UTC().Format(time.RFC3339)
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	err = enc.Encode(map[string]any{
		"_id": full, "_rev": strconv.FormatInt(found.pkg.Rev, 10), "name": full,
		"dist-tags": tags, "versions": versions, "time": times, "readme": readme,
	})
	return out.Bytes(), err
}

type npmPublishDoc struct {
	Name     string            `json:"name"`
	DistTags map[string]string `json:"dist-tags"`
	Versions map[string]struct {
		Dist struct {
			Shasum    string `json:"shasum"`
			Integrity string `json:"integrity"`
		} `json:"dist"`
	} `json:"versions"`
	Attachments map[string]json.RawMessage `json:"_attachments"`
}

func (s *Server) npmPublish(w http.ResponseWriter, c regCall, orgSlug, name string) {
	r, ctx := c.r, c.r.Context()
	if c.actor.IsAnonymous() {
		regError(w, &packages.Error{Status: http.StatusUnauthorized, Msg: needToken})
		return
	}
	org, err := s.q.GetOrgBySlug(ctx, orgSlug)
	if err != nil || !s.publishesSomewhere(ctx, c.actor, org.ID) {
		regError(w, noPublishThere("@"+orgSlug))
		return
	}
	body, leave, err := receive(w, c, npmBodyLimit)
	if err != nil {
		regError(w, err)
		return
	}
	defer leave()
	var file *packages.Staged
	defer func() { file.Discard() }()
	raw, err := packages.SplitPublish(body, func(att string, data io.Reader) error {
		if !strings.HasSuffix(att, ".tgz") { // la procedencia (`--provenance`) no se guarda
			_, err := io.Copy(io.Discard, data)
			return err
		}
		if file != nil {
			return &packages.Error{Status: http.StatusUnprocessableEntity, Code: "invalid", Msg: "La publicación trae más de un archivo."} // idioma: no (protocolo del registro: lo recibe el cliente de paquetes)
		}
		var err error
		file, err = s.pkgs.Stage(ctx, org.ID, data, r.ContentLength/4*3, packages.MaxNPMFile)
		var own *packages.Error
		if errors.As(err, &own) && own.Status == http.StatusRequestEntityTooLarge {
			return &packages.Error{Status: own.Status, Code: own.Code, Msg: packages.TooLargeMsgFor(packages.NPM)}
		}
		return err
	})
	if err != nil {
		regError(w, err)
		return
	}
	bad := func(msg string) {
		regError(w, &packages.Error{Status: http.StatusUnprocessableEntity, Code: "invalid", Msg: msg})
	}
	var doc npmPublishDoc
	if json.Unmarshal(raw, &doc) != nil {
		bad("El documento de publicación no es JSON válido.") // idioma: no (protocolo del registro: lo recibe el cliente de paquetes)
		return
	}
	full := "@" + org.Slug + "/" + name
	switch {
	case file == nil:
		bad("La publicación no trae el archivo. jighub no admite `npm deprecate` ni cambiar metadatos: publica otra versión.") // idioma: no (protocolo del registro: lo recibe el cliente de paquetes)
		return
	case doc.Name != full || len(doc.Versions) != 1:
		bad("La publicación tiene que traer una sola versión de " + full + ".") // idioma: no (protocolo del registro: lo recibe el cliente de paquetes)
		return
	}
	var version string
	for v := range doc.Versions {
		version = v
	}
	f, err := file.Open()
	if err != nil {
		regError(w, err)
		return
	}
	tarball, err := packages.InspectNPM(f)
	_ = f.Close()
	if err != nil {
		regError(w, err)
		return
	}
	m := tarball.Manifest
	if pkgString(m["name"]) != full || pkgString(m["version"]) != version {
		bad("El package.json del archivo dice otro nombre u otra versión que la publicación.") // idioma: no (protocolo del registro: lo recibe el cliente de paquetes)
		return
	}
	dist := doc.Versions[version].Dist
	if err := packages.CheckIntegrity(file, dist.Shasum, dist.Integrity); err != nil {
		regError(w, err)
		return
	}
	manifest, err := packages.CleanManifest(m, tarball.Gyp)
	if err != nil {
		regError(w, err)
		return
	}
	p, err := s.npmProject(ctx, c.actor, org, name, m)
	if err != nil {
		regError(w, err)
		return
	}
	// El token y los permisos se miran otra vez: recibir el archivo puede tardar.
	again, ok := s.registryCaller(w, r)
	if !ok {
		return
	}
	u, err := s.mayPublish(ctx, again.actor, p)
	if err != nil {
		regError(w, err)
		return
	}
	declared, has := declaredTx(m)
	tx, err := s.sourceTx(ctx, p, declared, has)
	if err != nil {
		regError(w, err)
		return
	}
	var tags []string
	for t, v := range doc.DistTags {
		if v == version {
			tags = append(tags, t)
		}
	}
	pkg, _, err := s.pkgs.Publish(ctx, packages.Publication{
		Project: p, Format: packages.NPM, Name: name, Version: version, Filename: name + "-" + version + ".tgz",
		Tx: tx, TxDeclared: has, Manifest: manifest, Readme: tarball.Readme, Tags: tags, By: u.Handle, ByID: u.ID, ByAgent: u.Kind == "agent", File: file,
	})
	if err != nil {
		regError(w, err)
		return
	}
	regJSON(w, http.StatusCreated, map[string]any{"ok": true, "id": full, "rev": strconv.FormatInt(pkg.Rev, 10)})
}

func pkgString(v any) string { s, _ := v.(string); return s }

// declaredTx es `"jighub": {"tx": 12}` del package.json.
func declaredTx(m map[string]any) (uint64, bool) {
	j, _ := m["jighub"].(map[string]any)
	n, ok := j["tx"].(float64)
	if !ok || n < 0 || n > 1<<53 {
		return 0, ok
	}
	return uint64(n), true
}

// declaredProject es el proyecto que nombra el package.json: `"jighub": {"project": "web"}` o un `repository` de esta
// instalación.
func declaredProject(m map[string]any, base, org string) string {
	if j, ok := m["jighub"].(map[string]any); ok {
		if p := pkgString(j["project"]); p != "" {
			return strings.TrimPrefix(p, org+"/")
		}
	}
	repo := pkgString(m["repository"])
	if o, ok := m["repository"].(map[string]any); ok {
		repo = pkgString(o["url"])
	}
	repo = strings.TrimPrefix(repo, "git+")
	if rest, ok := strings.CutPrefix(repo, strings.TrimRight(base, "/")+"/"+org+"/"); ok {
		slug, _, _ := strings.Cut(rest, "/")
		return strings.TrimSuffix(slug, ".git")
	}
	return ""
}

// npmProject decide de qué proyecto es lo que se publica: el del paquete si ya existe; si no, el que diga package.json; y si
// no dice, el que se llame como el paquete.
func (s *Server) npmProject(ctx context.Context, actor authz.Actor, org store.Organization, name string, m map[string]any) (store.Project, error) {
	slug := declaredProject(m, s.cfg.BaseURL, org.Slug)
	pkg, err := s.pkgs.Get(ctx, org.ID, packages.NPM, name)
	switch {
	case err == nil:
		p, err := s.q.GetProjectByID(ctx, pkg.ProjectID)
		if err != nil {
			return p, err
		}
		res := authz.ProjectRes(p)
		publishes := s.authz.Can(ctx, actor, authz.PackagePublish, res)
		if publishes && (slug == "" || slug == p.Slug) {
			return p, nil
		}
		// De quién es solo lo sabe quien ya ve ese proyecto.
		switch {
		case !publishes && !s.authz.Can(ctx, actor, authz.PackageRead, res):
			return p, packages.ErrTaken
		case !publishes:
			return p, &packages.Error{Status: http.StatusForbidden, Msg: "«@" + org.Slug + "/" + name + "» es del proyecto " + org.Slug + "/" + p.Slug + // idioma: no (protocolo del registro: lo recibe el cliente de paquetes)
				" y este token no publica ahí: usa uno con package.publish para ese proyecto, o publica con otro nombre."} // idioma: no (protocolo del registro: lo recibe el cliente de paquetes)
		}
		return p, &packages.Error{Status: http.StatusConflict, Code: "name_taken", Msg: "«@" + org.Slug + "/" + name + "» ya es del proyecto " + org.Slug + "/" + p.Slug + // idioma: no (protocolo del registro: lo recibe el cliente de paquetes)
			" y el package.json nombra otro: corrige «jighub.project» (o «repository»), o publica con otro nombre."} // idioma: no (protocolo del registro: lo recibe el cliente de paquetes)
	case !errors.Is(err, packages.ErrNotFound):
		return store.Project{}, err
	}
	if slug == "" {
		slug = name
	}
	p, err := s.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: slug})
	if err != nil || !s.authz.Can(ctx, actor, authz.PackageRead, authz.ProjectRes(p)) {
		return p, &packages.Error{Status: http.StatusUnprocessableEntity, Code: "no_project",
			Msg: "No se sabe de qué proyecto es el paquete: añade al package.json \"jighub\": {\"project\": \"nombre-del-proyecto\"} con un proyecto de " + org.Slug + " donde puedas publicar."} // idioma: no (protocolo del registro: lo recibe el cliente de paquetes)
	}
	return p, nil
}

// npmUnpublish es `npm unpublish paquete@versión`: llega el índice sin las versiones que se quitan.
func (s *Server) npmUnpublish(w http.ResponseWriter, c regCall, org, name, rev string) {
	ctx := c.r.Context()
	found, err := s.visiblePackage(ctx, c.actor, org, packages.NPM, name)
	if err == nil {
		err = s.mayRetract(ctx, c.actor, found.p)
	}
	if err != nil {
		regError(w, err)
		return
	}
	vs, err := s.pkgs.Versions(ctx, found.pkg.ID)
	if err != nil {
		regError(w, err)
		return
	}
	known := make([]string, len(vs))
	for i, v := range vs {
		known[i] = v.Version
	}
	body, leave, err := receive(w, c, maxPackumentUpload)
	if err != nil {
		regError(w, err)
		return
	}
	defer leave()
	kept, err := packages.KeptVersions(body, known)
	if err == nil {
		err = s.pkgs.RetractOthers(ctx, found.p, found.pkg, rev, kept, c.actor)
	}
	if err != nil {
		regError(w, err)
		return
	}
	regJSON(w, http.StatusCreated, map[string]bool{"ok": true})
}

// npmTags es `npm dist-tag`.
func (s *Server) npmTags(w http.ResponseWriter, c regCall, org, name string, tail []string) {
	r, ctx := c.r, c.r.Context()
	if len(tail) == 0 || tail[0] != "dist-tags" || len(tail) > 2 {
		regError(w, packages.ErrNotFound)
		return
	}
	found, err := s.visiblePackage(ctx, c.actor, org, packages.NPM, name)
	if err != nil {
		regError(w, notSeen(c.actor, err))
		return
	}
	switch {
	case len(tail) == 1 && (r.Method == http.MethodGet || r.Method == http.MethodHead):
		vs, err := s.pkgs.Versions(ctx, found.pkg.ID)
		if err != nil {
			regError(w, err)
			return
		}
		tags := map[string]string{}
		for _, v := range vs {
			for _, t := range v.Tags {
				tags[t] = v.Version
			}
		}
		regJSON(w, http.StatusOK, tags)
		return
	case len(tail) != 2:
		regError(w, packages.ErrNotFound)
		return
	}
	if _, err := s.mayPublish(ctx, c.actor, found.p); err != nil {
		regError(w, err)
		return
	}
	switch r.Method {
	case http.MethodPut, http.MethodPost:
		var version string
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&version) != nil {
			regError(w, &packages.Error{Status: http.StatusUnprocessableEntity, Code: "invalid", Msg: "Falta la versión."}) // idioma: no (protocolo del registro: lo recibe el cliente de paquetes)
			return
		}
		err = s.pkgs.SetTag(ctx, found.pkg, tail[1], version, c.actor)
	case http.MethodDelete:
		err = s.pkgs.DeleteTag(ctx, found.pkg, tail[1], c.actor)
	default:
		err = packages.ErrNotFound
	}
	if err != nil {
		regError(w, err)
		return
	}
	s.auditPackage(ctx, found.p, "package.tagged", "@"+org+"/"+name, map[string]any{"etiqueta": tail[1], "método": r.Method}) // idioma: no (protocolo del registro: lo recibe el cliente de paquetes)
	regJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---------- genéricos ----------

// genericRoute es /registry/generic/{org}/{proyecto}/{nombre}/{versión}[/{archivo}].
func (s *Server) genericRoute(w http.ResponseWriter, c regCall, rest string) {
	r, ctx := c.r, c.r.Context()
	segs := strings.Split(rest, "/")
	if r.Method == http.MethodPost {
		w.Header().Set("Allow", "GET, HEAD, PUT, DELETE")
		regError(w, &packages.Error{Status: http.StatusMethodNotAllowed, Code: "method_not_allowed", Msg: "Se publica con PUT y el archivo como cuerpo (curl -X PUT --data-binary @archivo), no con POST."}) // idioma: no (protocolo del registro: lo recibe el cliente de paquetes)
		return
	}
	if r.Method == http.MethodPut && len(segs) != 5 {
		regError(w, &packages.Error{Status: http.StatusUnprocessableEntity, Code: "invalid", Msg: "La dirección para publicar es " + genericPrefix + "organización/proyecto/nombre/versión/archivo."}) // idioma: no (protocolo del registro: lo recibe el cliente de paquetes)
		return
	}
	if len(segs) != 4 && len(segs) != 5 {
		regError(w, packages.ErrNotFound)
		return
	}
	orgSlug, project, name, version := segs[0], segs[1], segs[2], segs[3]
	// Antes de buscar nada: que un anónimo no distinga un proyecto privado de uno que no existe.
	if r.Method == http.MethodPut && c.actor.IsAnonymous() {
		regError(w, &packages.Error{Status: http.StatusUnauthorized, Msg: needToken})
		return
	}
	if len(segs) == 5 && r.Method == http.MethodPut {
		s.genericPublish(w, c, orgSlug, project, name, version, segs[4])
		return
	}
	found, err := s.visiblePackage(ctx, c.actor, orgSlug, packages.Generic, name)
	if err == nil && !nombres.SameProject(found.p.Slug, project) {
		err = packages.ErrNotFound
	}
	if err != nil {
		regError(w, notSeen(c.actor, err))
		return
	}
	vs, err := s.pkgs.Versions(ctx, found.pkg.ID)
	if err != nil {
		regError(w, err)
		return
	}
	v, ok := packages.Find(vs, version)
	if !ok || !v.Retracted.IsZero() && r.Method != http.MethodDelete {
		regError(w, packages.NoVersion(name, version))
		return
	}
	switch {
	case len(segs) == 4 && r.Method == http.MethodDelete:
		if err := s.mayRetract(ctx, c.actor, found.p); err != nil {
			regError(w, err)
			return
		}
		if err := s.pkgs.Retract(ctx, found.p, found.pkg, version, c.actor); err != nil {
			regError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case len(segs) == 5 && (r.Method == http.MethodGet || r.Method == http.MethodHead) && v.File != nil && segs[4] == v.File.Name:
		s.serveFile(w, r, v)
	case len(segs) == 5 && r.Method == http.MethodGet && v.File != nil && segs[4] == v.File.Name+".sha256":
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Disposition", descargaDisposition(segs[4]))
		_, _ = io.WriteString(w, v.File.SHA256+"  "+v.File.Name+"\n")
	case len(segs) == 5 && (r.Method == http.MethodGet || r.Method == http.MethodHead) && v.File != nil:
		regError(w, &packages.Error{Status: http.StatusNotFound, Code: "not_found", Msg: "La versión " + v.Version + " no tiene ese archivo: el suyo es «" + v.File.Name + "»."}) // idioma: no (protocolo del registro: lo recibe el cliente de paquetes)
	default:
		regError(w, packages.ErrNotFound)
	}
}

func (s *Server) genericPublish(w http.ResponseWriter, c regCall, orgSlug, project, name, version, rawFile string) {
	r, ctx := c.r, c.r.Context()
	invalid := func(msg string) {
		regError(w, &packages.Error{Status: http.StatusUnprocessableEntity, Code: "invalid", Msg: msg})
	}
	// Que no exista y que no se vea contestan lo mismo.
	missing := noPublishThere(orgSlug + "/" + project)
	org, err := s.q.GetOrgBySlug(ctx, orgSlug)
	if err != nil {
		regError(w, missing)
		return
	}
	p, err := s.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: project})
	if err != nil {
		regError(w, missing)
		return
	}
	u, err := s.mayPublish(ctx, c.actor, p)
	if errors.Is(err, packages.ErrNotFound) {
		err = missing
	}
	if err != nil {
		regError(w, err)
		return
	}
	file, err := releases.CleanAttachmentName(rawFile)
	if err != nil || file != path.Base(rawFile) {
		invalid("El nombre del archivo no se admite.") // idioma: no (protocolo del registro: lo recibe el cliente de paquetes)
		return
	}
	if !packages.ValidName(packages.Generic, name) || !packages.ValidVersion(packages.Generic, version) {
		invalid("El nombre (minúsculas, números y . _ -) o la versión no se admiten.") // idioma: no (protocolo del registro: lo recibe el cliente de paquetes)
		return
	}
	var declared uint64
	has := r.URL.Query().Get("tx") != ""
	if has {
		if declared, err = strconv.ParseUint(strings.TrimPrefix(r.URL.Query().Get("tx"), "@"), 10, 64); err != nil {
			invalid("`tx` es el número de un cambio, por ejemplo tx=12.") // idioma: no (protocolo del registro: lo recibe el cliente de paquetes)
			return
		}
	}
	tx, err := s.sourceTx(ctx, p, declared, has)
	if err != nil {
		regError(w, err)
		return
	}
	body, leave, err := receive(w, c, genericBodyLimit)
	if err != nil {
		regError(w, err)
		return
	}
	defer leave()
	staged, err := s.pkgs.Stage(ctx, p.OrgID, body, r.ContentLength, packages.MaxGenericFile)
	if err != nil {
		regError(w, err)
		return
	}
	defer staged.Discard()
	if want := r.Header.Get("X-Checksum-Sha256"); want != "" && !strings.EqualFold(want, staged.SHA256) {
		invalid("La suma SHA-256 no coincide con X-Checksum-Sha256: el archivo se dañó por el camino.") // idioma: no (protocolo del registro: lo recibe el cliente de paquetes)
		return
	}
	again, ok := s.registryCaller(w, r)
	if !ok {
		return
	}
	if u, err = s.mayPublish(ctx, again.actor, p); err != nil {
		regError(w, err)
		return
	}
	_, v, err := s.pkgs.Publish(ctx, packages.Publication{
		Project: p, Format: packages.Generic, Name: name, Version: version, Filename: file,
		Tx: tx, TxDeclared: has, By: u.Handle, ByID: u.ID, ByAgent: u.Kind == "agent", File: staged,
	})
	if err != nil {
		regError(w, err)
		return
	}
	regJSON(w, http.StatusCreated, map[string]any{"name": "@" + org.Slug + "/" + name, "version": v.Version, "file": file, "tx": v.Tx, "sha256": staged.SHA256, "size": staged.Size})
}
