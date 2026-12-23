package web

// Ajustes → Alertas de atasco: con qué umbrales avisa jighub de que el enjambre se atasca y qué alertas ha habido
// (internal/atasco). Los umbrales los cambia una persona con los ajustes del proyecto: ni un agente ni un token. La API solo
// los enseña.

import (
	"errors"
	"net/http"
	"strconv"

	"jighub/internal/atasco"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		const b = "/{org}/{proj}/ajustes/alertas"
		p.HandleFunc("GET "+b, s.project(s.stallPage))
		p.HandleFunc("POST "+b, s.project(s.writer(authz.ProjectSettings, s.stallSave)))
	})
	auditLabels[audit.StallSettings] = "Cambió los umbrales de las alertas de atasco"
}

// stallShown es cuántas alertas enseña la pantalla, las abiertas primero.
const stallShown = 30

// StallVM es la pantalla.
type StallVM struct {
	PS      ProjectSettingsVM
	Fields  []StallField
	Alerts  []store.StallAlert
	Checked string // cuándo se miró por última vez; vacío: todavía no
	Alert   string
}

// StallField es un umbral: lo guardado (o lo escrito), su margen y el de fábrica.
type StallField struct {
	Name, Label, Value, Help string
	Max                      int
}

func stallFields(set atasco.Settings) []StallField {
	d := atasco.Defaults()
	help := func(lo, hi, def int) string {
		return "De " + strconv.Itoa(lo) + " a " + strconv.Itoa(hi) + "; 0 la apaga. De fábrica, " + strconv.Itoa(def) + "."
	}
	return []StallField{
		{Name: "sin_entrar", Label: "Minutos sin que entre nada, habiendo trabajo en la cola y agentes activos", Value: strconv.Itoa(set.NoLandMinutes),
			Max: atasco.MaxMinutes, Help: help(atasco.MinMinutes, atasco.MaxMinutes, d.NoLandMinutes)},
		{Name: "rojo", Label: "Minutos con el tronco en rojo", Value: strconv.Itoa(set.RedMinutes),
			Max: atasco.MaxMinutes, Help: help(atasco.MinMinutes, atasco.MaxMinutes, d.RedMinutes)},
		{Name: "revertidos", Label: "Porcentaje de lo entrado en la última hora que se revierte (con 3 reversiones o más)", Value: strconv.Itoa(set.RevertPercent),
			Max: 100, Help: help(1, 100, d.RevertPercent)},
		{Name: "seguidas", Label: "Veces seguidas que choca un archivo o falla un issue", Value: strconv.Itoa(set.Repeat),
			Max: atasco.MaxRepeat, Help: help(atasco.MinRepeat, atasco.MaxRepeat, d.Repeat)},
		{Name: "maquina", Label: "Minutos que una tarea lleva en la cola sin que ninguna máquina la tome", Value: strconv.Itoa(set.RunnerMinutes),
			Max: atasco.MaxRunnerMinutes, Help: help(atasco.MinMinutes, atasco.MaxRunnerMinutes, d.RunnerMinutes)},
	}
}

// stallVM arma la pantalla con lo guardado. ok=false: ya respondió.
func (s *Server) stallVM(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) (StallVM, bool) {
	base, _, ok := s.settingsBase(w, r, ref, u, "alertas", "Alertas de atasco")
	if !ok {
		return StallVM{}, false
	}
	ctx := r.Context()
	vm := StallVM{PS: base}
	set, _, err := atasco.SettingsOf(ctx, s.q, ref.Project.ID)
	if err == nil {
		vm.Alerts, err = atasco.List(ctx, s.q, ref.Project.ID, stallShown)
	}
	if err == nil {
		at, e := atasco.CheckedAt(ctx, s.q, ref.Project.ID)
		if err = e; e == nil && !at.IsZero() {
			vm.Checked = fechaHora(at)
		}
	}
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No se pudieron leer las alertas", "Es un fallo nuestro; inténtalo de nuevo.")
		return vm, false
	}
	vm.Fields = stallFields(set)
	return vm, true
}

func (s *Server) stallPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if vm, ok := s.stallVM(w, r, ref, u); ok {
		s.render(w, r, http.StatusOK, stallView(vm))
	}
}

func (s *Server) stallSave(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	if !personHere(r, u) {
		s.fail(w, r, http.StatusForbidden, "Los umbrales los cambia una persona", "Ni los agentes ni los tokens los editan.")
		return
	}
	if !s.formOrFail(w, r) {
		return
	}
	// Vacío es «el de fábrica»; lo que no es un número, -1, que no pasa el margen (0 apaga).
	read := func(name string, def int) int {
		raw := formVal(r, name)
		if raw == "" {
			return def
		}
		n, err := strconv.Atoi(raw)
		if err != nil {
			return -1
		}
		return n
	}
	d := atasco.Defaults()
	in := atasco.Settings{NoLandMinutes: read("sin_entrar", d.NoLandMinutes), RedMinutes: read("rojo", d.RedMinutes),
		RevertPercent: read("revertidos", d.RevertPercent), Repeat: read("seguidas", d.Repeat), RunnerMinutes: read("maquina", d.RunnerMinutes)}
	err := atasco.SaveSettings(r.Context(), s.q, ref.Project.ID, u.ID, in)
	if err == nil {
		s.audit.Log(r.Context(), audit.Event{OrgID: &ref.Project.OrgID, Action: audit.StallSettings, ResourceKind: "project",
			ResourceID: ref.Project.ID.String(), IP: clientIP(r), Detail: map[string]any{"sin_entrar": in.NoLandMinutes, "rojo": in.RedMinutes,
				"revertidos": in.RevertPercent, "seguidas": in.Repeat, "maquina": in.RunnerMinutes}}.By(authz.ActorOf(u)))
		s.finish(w, r, ref.Base()+"/ajustes/alertas", nil, "Guardado. Cuenta desde la próxima comprobación.")
		return
	}
	vm, ok := s.stallVM(w, r, ref, &u)
	if !ok {
		return
	}
	for i, f := range vm.Fields {
		vm.Fields[i].Value = formVal(r, f.Name)
	}
	status := http.StatusUnprocessableEntity
	if errors.Is(err, atasco.ErrSettings) {
		vm.Alert = capitalize(err.Error()) + "."
	} else {
		status, vm.Alert = http.StatusInternalServerError, ownFault(r.Context(), "No se guardó. Prueba otra vez en un momento.", err)
	}
	s.render(w, r, status, stallView(vm))
}
