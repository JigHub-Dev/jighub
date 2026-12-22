package web

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/motivo"
	"jighub/internal/onboarding"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// Espejo entrante (docs/ESPEJO-ENTRANTE.md): Ajustes del proyecto → Espejo. El servicio y el trabajo están en internal/onboarding y
// internal/jobs; aquí la pantalla, sus formularios y el webhook que avisa de cambios.

const (
	mirrorHookPrefix = "/hooks/espejo/"
	bodyLimitHook    = 5 << 20
	// Avisos que se leen a la vez (con bodyLimitHook, lo más que ocupan en memoria) y lo que tarda cada uno en llegar.
	hookConcurrency = 8
	// De esos, cada dirección tiene como mucho hookPerSource, y de ellos uno por espejo y dos por organización: quien manda los
	// suyos a cuentagotas gasta sitios suyos, no los de quien avisa desde otra. Para llegar hasta aquí sin el secreto basta el id
	// de un espejo, así que un tope por espejo a secas lo podría gastar un extraño.
	hookPerSource = 2
	hookPerMirror = 1
	hookPerOrg    = 2
	hookReadTime  = 15 * time.Second
)

var (
	hookReads   = make(chan struct{}, hookConcurrency)
	hookReading = hookShares{n: map[hookKey]int{}}
)

// hookKey es lo que se cuenta: un espejo, una organización o (con id nulo) todo, visto desde una dirección.
type hookKey struct {
	id     uuid.UUID
	source string
}

// hookShares cuenta los avisos en curso.
type hookShares struct {
	mu sync.Mutex
	n  map[hookKey]int
}

// take aparta un turno para lo que llega de source a un espejo y a su organización; false si ya se gastaron los suyos. source
// vacío es un aviso ya autenticado (GitLab): se cuenta aparte, donde nadie sin el secreto gasta nada.
func (h *hookShares) take(mirror, org uuid.UUID, source string) (release func(), ok bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	keys := []hookKey{{mirror, source}, {org, source}}
	if h.n[keys[0]] >= hookPerMirror || h.n[keys[1]] >= hookPerOrg {
		return nil, false
	}
	if source != "" {
		all := hookKey{source: source}
		if h.n[all] >= hookPerSource {
			return nil, false
		}
		keys = append(keys, all)
	}
	for _, k := range keys {
		h.n[k]++
	}
	return func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		for _, k := range keys {
			if h.n[k]--; h.n[k] <= 0 {
				delete(h.n, k)
			}
		}
	}, true
}

// hookShaped dice si las cabeceras pueden ser las de un aviso: la firma de GitHub bien formada o el secreto de GitLab.
func hookShaped(d onboarding.HookDelivery) bool {
	if d.Signature != "" {
		sum, ok := strings.CutPrefix(d.Signature, "sha256=")
		b, err := hex.DecodeString(sum)
		return ok && err == nil && len(b) == sha256.Size
	}
	return d.GitLabToken != ""
}

// mirrorHook recibe el aviso de GitHub o GitLab. No lee la sesión y contesta lo mismo a un espejo que no existe que a una firma mala.
func (s *Server) mirrorHook(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	if s.onb == nil {
		http.Error(w, "no disponible", http.StatusServiceUnavailable)
		return
	}
	if s.onb.GitMirrorOff { // apagados: ni se mira la base ni se lee el cuerpo
		http.Error(w, "no encontrado", http.StatusNotFound)
		return
	}
	// Antes de leer sus megas: un aviso tiene que ir a un espejo que existe, con una firma que pueda ser buena.
	id, err := uuid.Parse(r.PathValue("id"))
	d := onboarding.HookDelivery{Signature: r.Header.Get("X-Hub-Signature-256"), GitLabToken: r.Header.Get("X-Gitlab-Token")}
	if err != nil || !hookShaped(d) {
		http.Error(w, "no autorizado", http.StatusUnauthorized)
		return
	}
	org, ok, err := s.onb.MirrorHookExpected(r.Context(), id, d)
	if err != nil {
		slog.Error("espejo: no se pudo comprobar un aviso", "espejo", id, "error", err)
		http.Error(w, "inténtalo de nuevo", http.StatusInternalServerError)
		return
	}
	if !ok {
		http.Error(w, "no autorizado", http.StatusUnauthorized)
		return
	}
	// GitHub firma el cuerpo: hasta leerlo entero no se sabe si es quien dice. El de GitLab ya se comprobó en la cabecera.
	signed, source := d.Signature != "", ""
	if signed {
		source = "ip:" + tope.OriginKey(clientIP(r))
	}
	release, ok := hookReading.take(id, org, source)
	if !ok {
		hookBusy(w)
		return
	}
	defer release()
	// Un envío lento no se queda con el sitio: tiene hookReadTime para llegar entero.
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(hookReadTime))
	if signed { // el cuerpo de GitLab no se usa: ni se lee ni ocupa un sitio de lectura
		select {
		case hookReads <- struct{}{}:
			defer func() { <-hookReads }()
		default:
			hookBusy(w)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, bodyLimitHook))
		if err != nil {
			var big *http.MaxBytesError
			if errors.As(err, &big) {
				http.Error(w, "El cuerpo de la petición es demasiado grande.", http.StatusRequestEntityTooLarge)
				return
			}
			http.Error(w, "no se pudo leer", http.StatusBadRequest)
			return
		}
		d.Body = body
	}
	err = s.onb.ReceiveMirrorHook(r.Context(), id, d)
	switch {
	case errors.Is(err, onboarding.ErrHookRejected):
		http.Error(w, "no autorizado", http.StatusUnauthorized)
	case err != nil:
		slog.Error("espejo: no se pudo atender un aviso", "espejo", id, "error", err)
		http.Error(w, "inténtalo de nuevo", http.StatusInternalServerError)
	default:
		w.WriteHeader(http.StatusAccepted)
	}
}

func hookBusy(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "5")
	http.Error(w, "demasiados avisos a la vez", http.StatusServiceUnavailable)
}

func (s *Server) registerEspejo(p *http.ServeMux) {
	p.HandleFunc("GET /{org}/{proj}/ajustes/espejo", s.project(s.mirrorPage))
	p.HandleFunc("GET /{org}/{proj}/ajustes/espejo/estado", s.project(s.mirrorStatus))
	p.HandleFunc("POST /{org}/{proj}/ajustes/espejo", s.project(s.growing(s.mirrorEnable)))
	p.HandleFunc("POST /{org}/{proj}/ajustes/espejo/traer", s.project(s.growing(s.mirrorSyncNow)))
	p.HandleFunc("POST /{org}/{proj}/ajustes/espejo/pausar", s.project(s.mirrorPause))
	p.HandleFunc("POST /{org}/{proj}/ajustes/espejo/reanudar", s.project(s.mirrorResume))
	p.HandleFunc("POST /{org}/{proj}/ajustes/espejo/desactivar", s.project(s.mirrorDisable))
	p.HandleFunc("POST /{org}/{proj}/ajustes/espejo/secreto", s.project(s.mirrorRotateHook))
}

// MirrorRunRow es una corrida del historial.
type MirrorRunRow struct {
	At      time.Time
	Trigger string
	Kind    string // tipo de pastilla
	Label   string
	Count   int
	Message string
}

// MirrorVM es la pestaña «Espejo».
type MirrorVM struct {
	ProjectSettingsVM
	Soon       bool // los espejos están apagados (JIGHUB_GIT_MIRROR=off)
	NotHere    bool // jigd no admite `git_push`: aquí un espejo no puede funcionar
	ReviewHeld bool // el proyecto exige revisión: el espejo no puede traer nada
	Enabled    bool
	M          store.ProjectMirror
	URL        string
	Paused     bool
	Running    bool
	Pill       string
	PillLabel  string
	PauseNote  string // qué pasó y qué hacer, si está pausado
	NeedToken  bool
	CanToken   bool
	Runs       []MirrorRunRow
	Val        map[string]string
	Intervals  []IntervalOpt
	Error      string
	PollHref   string
	Next       time.Time
	LastSynced time.Time
	Prueba     jigd.Pruebas // quién prueba lo que trae el espejo
	HookURL    string       // vacío si quien mira no puede ver el secreto
	HookSecret string
	BySSH      bool
	PublicKey  string // la clave de despliegue, si el espejo entra por ssh
	KeyPlace   string
	KeyHref    string
}

// IntervalOpt es una opción de intervalo.
type IntervalOpt struct {
	Mins     int
	Label    string
	Selected bool
}

func intervalOptions(selectedMins int) []IntervalOpt {
	opts := []IntervalOpt{{5, "Cada 5 minutos", false}, {15, "Cada 15 minutos", false}, {30, "Cada 30 minutos", false}, {60, "Cada hora", false},
		{360, "Cada 6 horas", false}, {1440, "Cada día", false}}
	for i := range opts {
		opts[i].Selected = opts[i].Mins == selectedMins
	}
	return opts
}

// pauseNote explica en una frase por qué está pausado un espejo y qué hacer.
func pauseNote(reason string, bySSH bool) string {
	if bySSH {
		switch reason {
		case onboarding.PauseKey:
			return "Falta un paso: añade la clave de despliegue del proyecto al repositorio y reanuda."
		case onboarding.PauseToken:
			return "El servidor de git no aceptó la llave. Comprueba que la clave de despliegue del proyecto está añadida al repositorio y reanuda."
		case onboarding.PauseNotFound:
			return "El repositorio ya no existe, o la llave no está añadida en él."
		case onboarding.CodeHostKey:
			return "La clave del servidor de git cambió y jighub no se conectó. Quien administra jighub tiene que revisarlo antes de reanudar."
		}
	}
	switch reason {
	case "suspension":
		return "Se suspendió la cuenta que lo mantenía."
	case "manual":
		return "Lo pausó una persona."
	case onboarding.PauseLink:
		return "El proyecto dejó de estar enlazado con su proyecto de jig. Volver a enlazarlo no reanuda el espejo: revisa el enlace y reanúdalo tú."
	case onboarding.PauseClosed:
		return onboarding.CreationClosedMessage
	case onboarding.PauseSpace:
		return "No queda espacio para la copia del repositorio en la cuenta de su dueño. Libera sitio en Ajustes → Espacio y reanuda."
	case onboarding.PauseOwner:
		return "Quien activó este espejo ya no administra el proyecto. Revisa el origen y reanúdalo para que siga."
	case onboarding.PauseToken:
		return "El servidor de git rechazó el token. Pega uno nuevo con permiso de lectura y reanuda."
	case onboarding.PauseNotFound:
		return "El repositorio ya no existe, o el token no lo puede ver."
	case onboarding.PauseMoved:
		return "El repositorio se movió y jighub no sigue redirecciones con un token. Desactiva el espejo y crea otro con la dirección nueva."
	case onboarding.PauseBranchGone:
		return "La rama ya no existe en el origen. Desactiva el espejo y crea otro con la rama nueva."
	case onboarding.PauseDiverged:
		return "jig tiene cambios propios que git no conoce. jighub no los mezcla ni los pisa: revísalos y, si quieres seguir, reanuda."
	case onboarding.PauseNoCommonBase:
		return "El estado de jig no coincide con la historia del origen (el origen reescribió su historia, o hay cambios propios en jig). Revísalo antes de reanudar."
	case onboarding.PauseRefused:
		return "jig no aceptó una confirmación (la prueba rápida, un choque o una aprobación pendiente). Resuélvelo en jig y reanuda."
	case onboarding.PausePermission:
		return "Esta instalación no tiene permiso para traer cambios a este proyecto. Avisa a quien la administra."
	case onboarding.PauseNoObjects:
		return "jighub no puede leer el espejo git de jig: hace falta un disco común o una versión de jig que lo evite."
	case onboarding.PauseUnsupported:
		return onboarding.MirrorNotHere
	case onboarding.PauseReview:
		return onboarding.MirrorHeldByReview
	case onboarding.PauseTooBig:
		return "El repositorio pasa el tope de tamaño o de historia que admite esta instalación."
	}
	return "Se pausó para que alguien lo revise."
}

func mirrorPill(m store.ProjectMirror, running bool) (kind, label string) {
	switch {
	case m.Status == onboarding.MirrorPaused:
		return "aviso", "Pausado"
	case running:
		return "accion", "Sincronizando"
	case m.Error != "":
		return "peligro", "Último intento falló"
	}
	return "ok", "Activo"
}

func runPill(result string) (kind, label string) {
	switch result {
	case onboarding.RunOK:
		return "ok", "Trajo cambios"
	case onboarding.RunNothing:
		return "neutro", "Sin novedades"
	case onboarding.RunPaused:
		return "aviso", "Pausó"
	}
	return "peligro", "Falló"
}

// Off dice que aquí los espejos no traen nada: la página no ofrece lo que sirve para traer.
func (vm MirrorVM) Off() bool { return vm.Soon || vm.NotHere }

func (s *Server) mirrorVM(r *http.Request, base ProjectSettingsVM, ref ProjectRef, u *store.User) (MirrorVM, error) {
	ctx := r.Context()
	vm := MirrorVM{ProjectSettingsVM: base, Val: map[string]string{"rama": "main", "url": ""}, Intervals: intervalOptions(15)}
	vm.Soon = s.onb.GitMirrorOff
	vm.NotHere = !vm.Soon && !s.onb.MirrorsHere(ctx)
	vm.ReviewHeld = s.reviewHeld(ctx, ref)
	if st, err := s.loadStatus(ctx, ref.Project); err == nil { // sin estado no se dice nada de las pruebas
		vm.Prueba = st.Prueba
	}
	vm.CanToken = s.authz.Can(ctx, authz.ActorOf(*u), authz.ProjectVisibility, authz.ProjectRes(ref.Project))
	m, ok, err := s.onb.MirrorOf(ctx, ref.Project.ID)
	if err != nil || !ok {
		if err == nil { // un proyecto importado casi siempre se espeja de donde vino
			if imp, ierr := s.q.LatestImportOfProject(ctx, &ref.Project.ID); ierr == nil && (strings.HasPrefix(imp.SourceUrl, "https://") || onboarding.IsSSH(imp.SourceUrl)) {
				vm.Val["url"] = imp.SourceUrl
				if imp.DefaultBranch != "" {
					vm.Val["rama"] = imp.DefaultBranch
				}
			}
		}
		return vm, err
	}
	m.Error = motivo.Limpio(m.Error) // lo guardado antes tampoco sale crudo
	vm.Enabled, vm.M, vm.URL = true, m, onboarding.MirrorURL(m)
	vm.Paused = m.Status == onboarding.MirrorPaused
	vm.Running = m.RunningSince.Valid && time.Since(m.RunningSince.Time) < 2*time.Hour
	vm.Pill, vm.PillLabel = mirrorPill(m, vm.Running)
	vm.BySSH = onboarding.IsSSH(m.Url)
	vm.NeedToken = vm.Paused && !vm.BySSH && m.PauseReason == onboarding.PauseToken
	if vm.Paused {
		vm.PauseNote = pauseNote(m.PauseReason, vm.BySSH)
	}
	if vm.BySSH {
		if vm.PublicKey, _, err = s.onb.DeployKey(ctx, ref.Project.ID); err != nil {
			return vm, err
		}
		vm.KeyPlace, vm.KeyHref = onboarding.DeployKeyPlace(m.Url)
	}
	vm.LastSynced, vm.Next = m.LastSyncedAt.Time, m.NextRunAt.Time
	vm.PollHref = ref.Base() + "/ajustes/espejo/estado"
	runs, err := s.onb.MirrorRuns(ctx, m.ID, 20)
	if err != nil {
		return vm, err
	}
	for _, rn := range runs {
		kind, label := runPill(rn.Result)
		vm.Runs = append(vm.Runs, MirrorRunRow{At: rn.StartedAt.Time, Trigger: rn.Trigger, Kind: kind, Label: label, Count: int(rn.Commits), Message: motivo.Limpio(rn.Message)})
	}
	return vm, nil
}

func (s *Server) mirrorReady(w http.ResponseWriter, r *http.Request) bool {
	return s.onbReady(w, r)
}

func (s *Server) mirrorPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if !s.mirrorReady(w, r) {
		return
	}
	base, _, ok := s.settingsBase(w, r, ref, u, "espejo", "Espejo")
	if !ok {
		return
	}
	vm, err := s.mirrorVM(r, base, ref, u)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No se pudo leer el espejo", "Es un fallo nuestro; inténtalo de nuevo.")
		return
	}
	if vm.Enabled && vm.CanToken {
		secret, err := s.onb.MirrorHookSecret(r.Context(), accounts.Caller{Actor: authz.ActorOf(*u), IP: clientIP(r)}, ref.Project)
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No se pudo leer el espejo", "Es un fallo nuestro; inténtalo de nuevo.")
			return
		}
		vm.HookURL, vm.HookSecret = strings.TrimRight(s.cfg.BaseURL, "/")+mirrorHookPrefix+vm.M.ID.String(), secret
		noStore(w)
	}
	s.render(w, r, http.StatusOK, mirrorSettingsPage(vm))
}

func (s *Server) mirrorRotateHook(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.onbReady(w, r) || !s.formOrFail(w, r) {
		return
	}
	err := s.onb.RotateMirrorHook(r.Context(), c, ref.Project)
	s.finish(w, r, ref.Base()+"/ajustes/espejo", err, "Secreto nuevo: cámbialo en el webhook del repositorio.")
}

// mirrorStatus es el panel de estado que la página se pide sola mientras el espejo sincroniza.
func (s *Server) mirrorStatus(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if !s.mirrorReady(w, r) {
		return
	}
	base, _, ok := s.settingsBase(w, r, ref, u, "espejo", "Espejo")
	if !ok {
		return
	}
	vm, err := s.mirrorVM(r, base, ref, u)
	if err != nil {
		http.Error(w, "error", http.StatusInternalServerError)
		return
	}
	noStore(w)
	s.render(w, r, http.StatusOK, mirrorPanel(vm))
}

func (s *Server) mirrorEnable(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.onbReady(w, r) || !s.formOrFail(w, r) {
		return
	}
	mins, _ := strconv.Atoi(formVal(r, "intervalo"))
	m, err := s.onb.EnableMirror(r.Context(), c, onboarding.MirrorRequest{Project: ref.Project, URL: formVal(r, "url"), Branch: formVal(r, "rama"),
		Token: formVal(r, "token"), Interval: time.Duration(mins) * time.Minute})
	enabled := "Espejo activado: la primera sincronización ya está en la cola."
	if m.PauseReason == onboarding.PauseKey {
		enabled = "Espejo guardado. Añade la clave pública al repositorio y reanúdalo."
	}
	s.finish(w, r, ref.Base()+"/ajustes/espejo", err, enabled)
}

func (s *Server) mirrorSyncNow(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.onbReady(w, r) || !s.formOrFail(w, r) {
		return
	}
	err := s.onb.SyncMirrorNow(r.Context(), c, ref.Project)
	s.finish(w, r, ref.Base()+"/ajustes/espejo", err, "Sincronización pedida.")
}

func (s *Server) mirrorPause(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.onbReady(w, r) || !s.formOrFail(w, r) {
		return
	}
	err := s.onb.PauseMirror(r.Context(), c, ref.Project)
	s.finish(w, r, ref.Base()+"/ajustes/espejo", err, "Espejo pausado.")
}

func (s *Server) mirrorResume(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.onbReady(w, r) || !s.formOrFail(w, r) {
		return
	}
	err := s.onb.ResumeMirror(r.Context(), c, ref.Project, formVal(r, "token"))
	s.finish(w, r, ref.Base()+"/ajustes/espejo", err, "Espejo reanudado: se sincroniza enseguida.")
}

func (s *Server) mirrorDisable(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.onbReady(w, r) || !s.formOrFail(w, r) {
		return
	}
	err := s.onb.DisableMirror(r.Context(), c, ref.Project)
	s.finish(w, r, ref.Base()+"/ajustes/espejo", err, "Espejo desactivado. Lo que ya entró en jig se queda.")
}

// mirrorNotice pone en la portada del proyecto el aviso de un espejo pausado, solo a quien puede ajustarlo y si no hay otro aviso.
func (s *Server) mirrorNotice(r *http.Request, ref ProjectRef, pg *Page) {
	if s.onb == nil || s.onb.GitMirrorOff || !pg.CanSettings || pg.Flash != "" {
		return
	}
	m, ok := s.onb.PausedMirror(r.Context(), ref.Project.ID)
	if !ok || m.PauseReason == "manual" {
		return
	}
	pg.Flash = "El espejo con git está pausado: " + pauseNote(m.PauseReason, onboarding.IsSSH(m.Url)) + " Está en Ajustes → Espejo."
	pg.FlashKind = "aviso"
}

// inTime dice cuánto falta para t; TimeEl solo sabe contar hacia atrás.
func inTime(t time.Time) string {
	d := time.Until(t)
	switch {
	case d < time.Minute:
		return "ahora"
	case d < time.Hour:
		return "en " + itoaC(int(d.Round(time.Minute)/time.Minute)) + " min"
	}
	return "en " + itoaC(int(d.Round(time.Hour)/time.Hour)) + " h"
}
