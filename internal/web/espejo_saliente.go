package web

import (
	"context"
	"math"
	"net/http"
	"time"

	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/onboarding"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// Espejo saliente (docs/diseno/ESPEJO-SALIENTE.md): Ajustes del proyecto → Envío a git. El servicio está en internal/onboarding; aquí
// la pantalla y sus formularios. Configurar y reintentar piden la identidad recién confirmada; apagar, no.

func (s *Server) registerEnvio(p *http.ServeMux) {
	p.HandleFunc("GET /{org}/{proj}/ajustes/envio", s.project(s.pushPage))
	p.HandleFunc("POST /{org}/{proj}/ajustes/envio", s.project(s.growing(s.pushEnable)))
	p.HandleFunc("POST /{org}/{proj}/ajustes/envio/reintentar", s.project(s.growing(s.pushRetry)))
	p.HandleFunc("POST /{org}/{proj}/ajustes/envio/apagar", s.project(s.pushDisable))
}

// pushOffered dice si los ajustes del proyecto enseñan el envío: donde no se puede enviar, la opción no aparece, salvo que haya un
// destino guardado que apagar.
func (s *Server) pushOffered(ctx context.Context, ref vbase.ProjectRef) bool {
	if s.onb == nil {
		return false
	}
	if s.onb.PushMirrorsHere(ctx) == nil {
		return true
	}
	_, ok, err := s.onb.PushMirrorOf(ctx, ref.Project.ID)
	return ok && err == nil
}

func pushPill(ctx context.Context, m store.ProjectPushMirror, running bool) (kind, label string) {
	switch {
	case m.Status == onboarding.MirrorPaused:
		return "aviso", textos.EntregaBPildoraParado.T(ctx)
	case running:
		return "accion", textos.EntregaBPildoraEnviando.T(ctx)
	case m.Error != "":
		return "peligro", textos.EntregaBPildoraFallo.T(ctx)
	}
	return "ok", textos.EntregaBPildoraActivo.T(ctx)
}

func (s *Server) pushVM(r *http.Request, base vbase.ProjectSettingsVM, ref vbase.ProjectRef) (vcodigo.PushMirrorVM, error) {
	ctx := r.Context()
	vm := vcodigo.PushMirrorVM{ProjectSettingsVM: base, Private: ref.Project.Visibility != authz.VisPublic}
	var err error
	if vm.Off, err = s.onb.PushBlocked(ctx, ref.Project.OrgID); err != nil {
		return vm, err
	}
	m, ok, err := s.onb.PushMirrorOf(ctx, ref.Project.ID)
	if err != nil {
		return vm, err
	}
	if !ok {
		vm.Earlier, err = s.onb.EarlierReleases(ctx, ref.Project.ID, nil)
		return vm, err
	}
	if vm.Earlier, err = s.onb.EarlierReleases(ctx, ref.Project.ID, &m); err != nil {
		return vm, err
	}
	m.Error = onboarding.PushError(ctx, m)
	vm.Enabled, vm.M = true, m
	vm.Paused = m.Status == onboarding.MirrorPaused
	vm.Running = onboarding.PushRunning(m)
	vm.Pill, vm.PillLabel = pushPill(ctx, m, vm.Running)
	vm.LastSent = m.LastSentAt.Time
	if at := onboarding.PushRetryAt(m, vm.Off); !at.IsZero() {
		vm.NextTry = max(1, int(math.Ceil(time.Until(at).Minutes())))
	}
	for i, t := range onboarding.SkippedTags(m) {
		if i == onboarding.ShownSkippedTags {
			vm.MoreTags = len(onboarding.SkippedTags(m)) - i
			break
		}
		vm.SkippedTags = append(vm.SkippedTags, vcodigo.SkippedTag{Tag: t.Tag, Why: t.Reason(ctx)})
	}
	vm.BySSH = onboarding.IsSSH(m.Url)
	if vm.BySSH {
		if vm.PublicKey, _, err = s.onb.DeployKey(ctx, ref.Project.ID); err != nil {
			return vm, err
		}
		vm.KeyPlace, vm.KeyHref = onboarding.DeployKeyPlaceIn(ctx, m.Url)
	}
	return vm, nil
}

func (s *Server) pushPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if !s.onbReady(w, r) {
		return
	}
	base, _, ok := s.settingsBase(w, r, ref, u, "envio", textos.EntregaBEnvioAGit.T(r.Context()))
	if !ok {
		return
	}
	if !base.CanPush { // aquí no existe el envío ni hay nada que apagar
		s.notFound(w, r)
		return
	}
	vm, err := s.pushVM(r, base, ref)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.EntregaBEnvioNoLeido.T(r.Context()), textos.EntregaBFalloNuestro.T(r.Context()))
		return
	}
	s.render(w, r, http.StatusOK, vcodigo.PushMirrorPage(vm))
}

func (s *Server) pushEnable(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.onbReady(w, r) || !s.formOrFail(w, r) {
		return
	}
	m, err := s.onb.EnablePushMirror(r.Context(), c, onboarding.PushMirrorRequest{Project: ref.Project, URL: formVal(r, "url"), Branch: formVal(r, "rama"),
		Token: formVal(r, "token"), AllowSecrets: allowedSecrets(r), TagEarlier: formVal(r, "etiquetas") == "anteriores"})
	if s.claveStop(w, r, ref, u, err, textos.EntregaBEnvioAGit.T(r.Context()), ref.Base()+"/ajustes/envio") {
		return
	}
	enabled := textos.EntregaBEnvioConfigurado.T(r.Context())
	if m.PauseReason == onboarding.PauseKey {
		enabled = textos.EntregaBEnvioAnadeClave.T(r.Context())
	}
	s.finish(w, r, ref.Base()+"/ajustes/envio", textos.EntregaAVisto(r.Context(), err), enabled)
}

func (s *Server) pushRetry(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.onbReady(w, r) || !s.formOrFail(w, r) {
		return
	}
	var err error
	if formVal(r, "etiquetas") == "anteriores" { // el botón de las versiones publicadas antes
		err = s.onb.TagEarlierReleases(r.Context(), c, ref.Project)
	} else {
		err = s.onb.RetryPushMirror(r.Context(), c, ref.Project, formVal(r, "token"), allowedSecrets(r)...)
	}
	if s.claveStop(w, r, ref, u, err, textos.EntregaBEnvioAGit.T(r.Context()), ref.Base()+"/ajustes/envio") {
		return
	}
	s.finish(w, r, ref.Base()+"/ajustes/envio", textos.EntregaAVisto(r.Context(), err), textos.EntregaBEnvioPedido.T(r.Context()))
}

func (s *Server) pushDisable(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.onbReady(w, r) || !s.formOrFail(w, r) {
		return
	}
	err := s.onb.DisablePushMirror(r.Context(), c, ref.Project)
	to := ref.Base() + "/ajustes/envio"
	if err == nil && !s.pushOffered(r.Context(), ref) { // donde ya no se ofrece, esa pantalla no existe
		to = ref.Base() + "/ajustes"
	}
	s.finish(w, r, to, textos.EntregaAVisto(r.Context(), err), textos.EntregaBEnvioApagado.T(r.Context()))
}

func init() {
	for k, v := range map[string]idioma.Texto{
		onboarding.ActPushEnabled:  textos.EntregaBAuditEnvioPuso,
		onboarding.ActPushSent:     textos.EntregaBAuditEnvioEnvio,
		onboarding.ActPushRetried:  textos.EntregaBAuditEnvioReintento,
		onboarding.ActPushPaused:   textos.EntregaBAuditEnvioParo,
		onboarding.ActPushDisabled: textos.EntregaBAuditEnvioApago,
	} {
		vbase.AuditText(k, v)
	}
}
