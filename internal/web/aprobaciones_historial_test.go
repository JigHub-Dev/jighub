package web

import (
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/web/vistas/vrevision"
)

func u64(n uint64) *uint64 { return &n }

// aprob arma una aprobación de jig para las pruebas: n es su número, state el de jig, by quien decidió ("" si sigue pendiente).
func aprob(n int, state, agent, zone, motive, by, reason string, created, decided int64, tx *uint64) jigd.Approval {
	a := jigd.Approval{ID: "A" + strconv.Itoa(n), State: state, Agent: agent, Motive: motive, Task: "tarea " + strconv.Itoa(n), CreatedMs: created, Tx: tx}
	if zone != "" {
		a.Reasons = []jigd.ApprovalReason{{Kind: "zone", Trigger: "path", Zone: zone, MatchedPaths: []string{zone + "/x.go"}}}
	}
	if by != "" {
		a.Decision = &jigd.ApprovalDecision{By: by, Human: by, Reason: reason, Time: decided}
	}
	return a
}

func ids(rows []vrevision.AprobHistRow) string {
	var out []string
	for _, r := range rows {
		out = append(out, r.ID)
	}
	return strings.Join(out, ",")
}

// fixture: A7 pendiente (pagos, bea) .. A1 rechazada (auth, ana). jig las da de la más nueva a la más antigua.
func fixture() []jigd.Approval {
	return []jigd.Approval{
		aprob(7, "pending", "bea", "pagos", "cambia el cobro", "", "", 7000, 0, nil),
		aprob(6, "approved", "ana", "auth", "sube el límite de intentos", "carmen", "", 6000, 6000+90_000, nil),
		aprob(5, "landed", "bea", "pagos", "arregla el redondeo", "carmen", "", 5000, 5000+3_600_000, u64(41)),
		aprob(4, "blocked", "robot", "ci", "cambia el pipeline", "ana", "", 4000, 4000+60_000, nil),
		aprob(3, "rejected", "robot", "pagos", "toca pagos sin prueba", "ana", "falta la prueba del cobro", 3000, 3000+7_200_000, nil),
		aprob(2, "landed", "ana", "", "documenta la zona", "carmen", "", 2000, 2000+30_000, u64(30)),
		aprob(1, "rejected", "ana", "auth", "borra la sesión", "carmen", "no se puede borrar", 1000, 1000+86_400_000, nil),
	}
}

func TestApprovalNumber(t *testing.T) {
	for in, want := range map[string]int{"A57": 57, "a7": 7, " A3 ": 3, "12": 12, "": 0, "x": 0, "A": 0, "-3": 0, "A-3": 0} {
		if got := approvalNumber(in); got != want {
			t.Errorf("approvalNumber(%q) = %d, esperaba %d", in, got, want)
		}
	}
}

func TestHistPagePagesByCursorNewestFirst(t *testing.T) {
	list := fixture()
	// El orden de entrada da igual: jighub ordena por número.
	list[0], list[6] = list[6], list[0]
	p1 := histPage(list, vrevision.AprobHistQuery{}, 3)
	if ids(p1.Rows) != "A7,A6,A5" || p1.Next != "A5" || p1.Matching != 7 || p1.Total != 7 {
		t.Fatalf("página 1: %s next=%q matching=%d total=%d", ids(p1.Rows), p1.Next, p1.Matching, p1.Total)
	}
	p2 := histPage(list, vrevision.AprobHistQuery{Antes: approvalNumber(p1.Next)}, 3)
	if ids(p2.Rows) != "A4,A3,A2" || p2.Next != "A2" || p2.Matching != 7 {
		t.Fatalf("página 2: %s next=%q matching=%d", ids(p2.Rows), p2.Next, p2.Matching)
	}
	p3 := histPage(list, vrevision.AprobHistQuery{Antes: approvalNumber(p2.Next)}, 3)
	if ids(p3.Rows) != "A1" || p3.Next != "" {
		t.Fatalf("página 3: %s next=%q", ids(p3.Rows), p3.Next)
	}
	// El cursor sigue valiendo si llegan aprobaciones nuevas mientras se lee.
	nueva := append([]jigd.Approval{aprob(8, "pending", "bea", "pagos", "otra", "", "", 8000, 0, nil)}, list...)
	if p := histPage(nueva, vrevision.AprobHistQuery{Antes: 5}, 3); ids(p.Rows) != "A4,A3,A2" {
		t.Fatalf("una aprobación nueva no mueve la página siguiente: %s", ids(p.Rows))
	}
	// Una página exacta no inventa «más antiguas».
	if p := histPage(list, vrevision.AprobHistQuery{}, 7); p.Next != "" || len(p.Rows) != 7 {
		t.Fatalf("página completa: next=%q rows=%d", p.Next, len(p.Rows))
	}
	// Un cursor pasado del final da una página vacía, no un error.
	if p := histPage(list, vrevision.AprobHistQuery{Antes: 1}, 3); len(p.Rows) != 0 || p.Next != "" || p.Matching != 7 {
		t.Fatalf("cursor al final: %+v", p)
	}
}

func TestHistPageFilters(t *testing.T) {
	list := fixture()
	cases := []struct {
		name string
		q    vrevision.AprobHistQuery
		want string
	}{
		{"pendiente", vrevision.AprobHistQuery{Estado: "pendiente"}, "A7"},
		{"aprobada junta approved y landed", vrevision.AprobHistQuery{Estado: "aprobada"}, "A6,A5,A2"},
		{"rechazada", vrevision.AprobHistQuery{Estado: "rechazada"}, "A3,A1"},
		{"bloqueada", vrevision.AprobHistQuery{Estado: "bloqueada"}, "A4"},
		{"zona", vrevision.AprobHistQuery{Zona: "pagos"}, "A7,A5,A3"},
		{"zona que no existe", vrevision.AprobHistQuery{Zona: "nada"}, ""},
		{"agente sin distinguir mayúsculas", vrevision.AprobHistQuery{Agente: "ROBOT"}, "A4,A3"},
		{"quien decidió", vrevision.AprobHistQuery{Decidio: "ana"}, "A4,A3"},
		{"quien decidió no incluye pendientes", vrevision.AprobHistQuery{Decidio: "carmen"}, "A6,A5,A2,A1"},
		{"texto en el motivo", vrevision.AprobHistQuery{Q: "REDONDEO"}, "A5"},
		{"texto en la tarea", vrevision.AprobHistQuery{Q: "tarea 6"}, "A6"},
		{"texto en el motivo de la decisión", vrevision.AprobHistQuery{Q: "prueba del cobro"}, "A3"},
		{"texto es el número", vrevision.AprobHistQuery{Q: "a2"}, "A2"},
		{"combinados", vrevision.AprobHistQuery{Estado: "aprobada", Zona: "pagos", Decidio: "carmen"}, "A5"},
		{"combinados sin coincidencia", vrevision.AprobHistQuery{Estado: "pendiente", Decidio: "ana"}, ""},
	}
	for _, c := range cases {
		got := histPage(list, c.q, 25)
		if ids(got.Rows) != c.want {
			t.Errorf("%s: %q, esperaba %q", c.name, ids(got.Rows), c.want)
		}
		if got.Matching != len(got.Rows) || got.Total != 7 {
			t.Errorf("%s: matching=%d total=%d con %d filas", c.name, got.Matching, got.Total, len(got.Rows))
		}
	}
	// Los selectores ofrecen lo que hay en todo el historial, no solo lo filtrado, sin repetir y en orden.
	got := histPage(list, vrevision.AprobHistQuery{Estado: "pendiente"}, 25)
	if strings.Join(got.Zonas, ",") != "auth,ci,pagos" || strings.Join(got.Agentes, ",") != "ana,bea,robot" || strings.Join(got.Decididores, ",") != "ana,carmen" {
		t.Errorf("opciones: zonas=%v agentes=%v decidieron=%v", got.Zonas, got.Agentes, got.Decididores)
	}
	// Con filtro y cursor, Matching cuenta todas las que cumplen (no solo las de después del cursor).
	got = histPage(list, vrevision.AprobHistQuery{Zona: "pagos", Antes: 5}, 25)
	if ids(got.Rows) != "A3" || got.Matching != 3 {
		t.Errorf("filtro con cursor: %s matching=%d", ids(got.Rows), got.Matching)
	}
}

func TestHistRowTellsWhoWhenWhyAndHowLong(t *testing.T) {
	byID := map[string]vrevision.AprobHistRow{}
	for _, r := range histPage(fixture(), vrevision.AprobHistQuery{}, 25).Rows {
		byID[r.ID] = r
	}
	if r := byID["A7"]; r.Decided || r.WaitTxt != "" || r.Entered != "" || len(r.ZoneNames) != 1 || len(r.Matched) != 1 {
		t.Errorf("la pendiente no tiene decisión ni espera: %+v", r)
	}
	if r := byID["A5"]; r.DecidedBy != "carmen" || r.WaitTxt != "1 h" || r.Entered != "@41" || r.DecidedAt.IsZero() || !r.Decided {
		t.Errorf("A5 aprobada y entrada: %+v", r)
	}
	if r := byID["A3"]; r.Reason != "falta la prueba del cobro" || r.WaitTxt != "2 h" || r.Entered != "" {
		t.Errorf("A3 rechazada: %+v", r)
	}
	if r := byID["A1"]; r.WaitTxt != "1 d" {
		t.Errorf("A1 tardó un día: %q", r.WaitTxt)
	}
	if r := byID["A6"]; r.WaitTxt != "1 min" || r.StateTxt != "aprobada, entrando" {
		t.Errorf("A6 aprobada y entrando: %q %q", r.WaitTxt, r.StateTxt)
	}
	// Una decisión con la hora anterior a la petición (relojes distintos) no enseña un tiempo negativo.
	a := aprob(9, "rejected", "ana", "auth", "x", "carmen", "no", 5000, 1000, nil)
	if r := histRowOf(a); r.WaitTxt != "" {
		t.Errorf("sin tiempo negativo: %q", r.WaitTxt)
	}
	b := aprob(10, "blocked", "ana", "auth", "x", "carmen", "", 1000, 2000, nil)
	b.Report = []byte(`{"code":"Conflict","message":"choca con @40"}`)
	if r := histRowOf(b); r.Report != "choca con @40" {
		t.Errorf("la bloqueada dice por qué no entró: %q", r.Report)
	}
}

func TestWaitTxt(t *testing.T) {
	for d, want := range map[time.Duration]string{
		0: "0 s", 45 * time.Second: "45 s", 59*time.Second + 900*time.Millisecond: "59 s", time.Minute: "1 min", 12 * time.Minute: "12 min",
		time.Hour: "1 h", 3*time.Hour + 5*time.Minute: "3 h 5 min", 24 * time.Hour: "1 d", 52 * time.Hour: "2 d 4 h",
	} {
		if got := waitTxt(d); got != want {
			t.Errorf("waitTxt(%v) = %q, esperaba %q", d, got, want)
		}
	}
}

func TestHistQueryFromURL(t *testing.T) {
	r := httptest.NewRequest("GET", "/equipo/jig/aprobaciones/historial?estado=aprobada&zona=+pagos+&agente=bea&decidio=ana&q=cobro&antes=A31", nil)
	q := histQueryOf(r)
	if q != (vrevision.AprobHistQuery{Estado: "aprobada", Zona: "pagos", Agente: "bea", Decidio: "ana", Q: "cobro", Antes: 31}) || !q.Active() {
		t.Fatalf("%+v", q)
	}
	// Un estado inventado o un cursor roto se ignoran en lugar de dar un error.
	q = histQueryOf(httptest.NewRequest("GET", "/x?estado=cualquiera&antes=zzz", nil))
	if q.Estado != "" || q.Antes != 0 || q.Active() {
		t.Fatalf("%+v", q)
	}
	// El cursor no es un filtro; los enlaces de paginación conservan los filtros y cambian el cursor.
	if (vrevision.AprobHistQuery{Antes: 5}).Active() {
		t.Error("el cursor no cuenta como filtro")
	}
	if got := (vrevision.AprobHistQuery{Estado: "aprobada", Q: "a b"}).Values(5).Encode(); got != "antes=A5&estado=aprobada&q=a+b" {
		t.Errorf("enlace: %q", got)
	}
	if got := (vrevision.AprobHistQuery{Estado: "aprobada"}).Values(0).Encode(); got != "estado=aprobada" {
		t.Errorf("sin cursor: %q", got)
	}
}

func TestHistOptionsKeepAValueFromTheURL(t *testing.T) {
	got := vrevision.HistOptions("Todas", "vieja", []string{"auth", "pagos"})
	if len(got) != 4 || got[0].Value != "" || got[0].Label != "Todas" || got[3].Value != "vieja" {
		t.Fatalf("%+v", got)
	}
	if got := vrevision.HistOptions("Todas", "pagos", []string{"auth", "pagos"}); len(got) != 3 {
		t.Fatalf("un valor que existe no se repite: %+v", got)
	}
	if got := vrevision.HistOptions("Todas", "", nil); len(got) != 1 {
		t.Fatalf("%+v", got)
	}
}
