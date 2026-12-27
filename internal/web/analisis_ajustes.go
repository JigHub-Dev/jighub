package web

// Ajustes → Análisis: con qué gravedad y con qué cobertura los informes dan el check por fallado, y si se avisa a quien
// mantiene de un resultado de seguridad grave nuevo (internal/analysis).

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/analysis"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		const b = "/{org}/{proj}/ajustes/analisis"
		p.HandleFunc("GET "+b, s.project(s.analysisSettingsPage))
		p.HandleFunc("POST "+b, s.project(s.writer(authz.ProjectSettings, s.analysisSettingsSave)))
		p.HandleFunc("POST "+b+"/umbrales", s.project(s.writer(authz.ProjectSettings, s.analysisThresholdSave)))
		p.HandleFunc("POST "+b+"/umbrales/quitar", s.project(s.writer(authz.ProjectSettings, s.analysisThresholdRemove)))
	})
	vbase.AuditLabels[audit.AnalysisSettings] = textos.CodigoAnalisisAuditAjustes.En(idioma.ES)
	vbase.AuditLabels[audit.AnalysisResultsGone] = textos.CodigoAnalisisAuditQuito.En(idioma.ES)
}

// analysisSettingsVM arma la pantalla con lo guardado. ok=false: ya respondió.
func (s *Server) analysisSettingsVM(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) (vcodigo.AnalysisSettingsVM, bool) {
	base, _, ok := s.settingsBase(w, r, ref, u, "analisis", textos.CodigoAnalisisAnalisis.T(r.Context()))
	if !ok {
		return vcodigo.AnalysisSettingsVM{}, false
	}
	vm := vcodigo.AnalysisSettingsVM{PS: base}
	set, err := s.analysis.Settings(r.Context(), ref.Project.ID)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.CodigoAnalisisNoAjustes.T(r.Context()), textos.CodigoAnalisisFalloNuestro.T(r.Context()))
		return vm, false
	}
	vm.Severity, vm.Coverage, vm.Notify, vm.All = set.GateSeverity, strconv.Itoa(set.GateCoverage), set.Notify, set.GateAll
	if vm.Thresholds, err = s.analysis.Thresholds(r.Context(), ref.Project.ID); err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.CodigoAnalisisNoAjustes.T(r.Context()), textos.CodigoAnalisisFalloNuestro.T(r.Context()))
		return vm, false
	}
	return vm, true
}

// analysisThresholdSave pone o cambia un umbral de las propuestas.
func (s *Server) analysisThresholdSave(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	if !s.formOrFail(w, r) {
		return
	}
	t := analysis.Threshold{Kind: r.PostFormValue("clase"), Tool: r.PostFormValue("herramienta"), Blocks: r.PostFormValue("bloquea") != "", Trunk: r.PostFormValue("principal") != ""}
	var err error
	if t.Kind == analysis.ThresholdCoverage {
		t.Min, err = strconv.Atoi(strings.TrimSpace(r.PostFormValue("minimo")))
	} else {
		t.Level = r.PostFormValue("nivel")
	}
	if err != nil {
		err = analysis.ErrThreshold
	} else {
		_, err = s.analysis.SaveThreshold(r.Context(), ref.Project, t, authz.ActorOf(u), clientIP(r))
	}
	s.analysisThresholdDone(w, r, ref, u, err)
}

func (s *Server) analysisThresholdRemove(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	if !s.formOrFail(w, r) {
		return
	}
	s.analysisThresholdDone(w, r, ref, u,
		s.analysis.RemoveThreshold(r.Context(), ref.Project, r.PostFormValue("clase"), r.PostFormValue("herramienta"), authz.ActorOf(u), clientIP(r)))
}

func (s *Server) analysisThresholdDone(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User, err error) {
	if err == nil {
		s.finish(w, r, ref.Base()+"/ajustes/analisis", nil, textos.CodigoAnalisisGuardado.T(r.Context()))
		return
	}
	vm, ok := s.analysisSettingsVM(w, r, ref, &u)
	if !ok {
		return
	}
	var agent *analysis.AgentError
	status := http.StatusUnprocessableEntity
	switch {
	case errors.As(err, &agent):
		status, vm.Alert = http.StatusForbidden, agent.In(r.Context())
	case errors.Is(err, analysis.ErrThreshold), errors.Is(err, analysis.ErrThresholdLimit):
		vm.Alert = idioma.Mensaje(r.Context(), err)
	case errors.Is(err, analysis.ErrNotFound):
		status, vm.Alert = http.StatusNotFound, textos.CodigoAnalisisUmbralNoEsta.T(r.Context())
	default:
		status, vm.Alert = http.StatusInternalServerError, ownFault(r.Context(), textos.CodigoAnalisisNoSeGuardoPrueba.T(r.Context()), err)
	}
	s.render(w, r, status, vcodigo.AnalysisSettingsView(vm))
}

func (s *Server) analysisSettingsPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if vm, ok := s.analysisSettingsVM(w, r, ref, u); ok {
		s.render(w, r, http.StatusOK, vcodigo.AnalysisSettingsView(vm))
	}
}

func (s *Server) analysisSettingsSave(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	if !s.formOrFail(w, r) {
		return
	}
	severity, coverage := r.PostFormValue("gravedad"), strings.TrimSpace(r.PostFormValue("cobertura"))
	notify, all := r.PostFormValue("aviso") != "", r.PostFormValue("todos") != ""
	minimum, err := 0, error(nil)
	if coverage != "" {
		minimum, err = strconv.Atoi(coverage)
	}
	if err != nil {
		err = analysis.ErrSettings
	} else {
		err = s.analysis.SaveSettings(r.Context(), ref.Project,
			analysis.Settings{GateSeverity: severity, GateCoverage: minimum, Notify: notify, GateAll: all}, authz.ActorOf(u), clientIP(r))
	}
	if err == nil {
		s.finish(w, r, ref.Base()+"/ajustes/analisis", nil, textos.CodigoAnalisisGuardado.T(r.Context()))
		return
	}
	vm, ok := s.analysisSettingsVM(w, r, ref, &u)
	if !ok {
		return
	}
	vm.Severity, vm.Coverage, vm.Notify, vm.All = severity, coverage, notify, all
	status := http.StatusUnprocessableEntity
	if errors.Is(err, analysis.ErrSettings) {
		vm.Alert = idioma.Mensaje(r.Context(), err)
	} else {
		status, vm.Alert = http.StatusInternalServerError, ownFault(r.Context(), textos.CodigoAnalisisNoSeGuardoPrueba.T(r.Context()), err)
	}
	s.render(w, r, status, vcodigo.AnalysisSettingsView(vm))
}
