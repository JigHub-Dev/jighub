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
	"jighub/internal/store"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		const b = "/{org}/{proj}/ajustes/analisis"
		p.HandleFunc("GET "+b, s.project(s.analysisSettingsPage))
		p.HandleFunc("POST "+b, s.project(s.writer(authz.ProjectSettings, s.analysisSettingsSave)))
	})
	auditLabels[audit.AnalysisSettings] = "Cambió los ajustes de los informes de análisis"
	auditLabels[audit.AnalysisResultsGone] = "Envió un informe de análisis que quitó resultados abiertos"
}

// AnalysisSettingsVM es la pantalla.
type AnalysisSettingsVM struct {
	PS       ProjectSettingsVM
	Severity string
	Coverage string // lo escrito en el campo
	Notify   bool
	All      bool // contar todo lo abierto, no solo lo nuevo
	Alert    string
}

// analysisSettingsVM arma la pantalla con lo guardado. ok=false: ya respondió.
func (s *Server) analysisSettingsVM(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) (AnalysisSettingsVM, bool) {
	base, _, ok := s.settingsBase(w, r, ref, u, "analisis", "Análisis")
	if !ok {
		return AnalysisSettingsVM{}, false
	}
	vm := AnalysisSettingsVM{PS: base}
	set, err := s.analysis.Settings(r.Context(), ref.Project.ID)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No se pudieron leer los ajustes", "Es un fallo nuestro; inténtalo de nuevo.")
		return vm, false
	}
	vm.Severity, vm.Coverage, vm.Notify, vm.All = set.GateSeverity, strconv.Itoa(set.GateCoverage), set.Notify, set.GateAll
	return vm, true
}

func (s *Server) analysisSettingsPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if vm, ok := s.analysisSettingsVM(w, r, ref, u); ok {
		s.render(w, r, http.StatusOK, analysisSettingsView(vm))
	}
}

func (s *Server) analysisSettingsSave(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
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
		s.finish(w, r, ref.Base()+"/ajustes/analisis", nil, "Guardado.")
		return
	}
	vm, ok := s.analysisSettingsVM(w, r, ref, &u)
	if !ok {
		return
	}
	vm.Severity, vm.Coverage, vm.Notify, vm.All = severity, coverage, notify, all
	status := http.StatusUnprocessableEntity
	if errors.Is(err, analysis.ErrSettings) {
		vm.Alert = err.Error()
	} else {
		status, vm.Alert = http.StatusInternalServerError, ownFault(r.Context(), "No se guardó. Prueba otra vez en un momento.", err)
	}
	s.render(w, r, status, analysisSettingsView(vm))
}
