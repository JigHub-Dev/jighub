package ritmo

import (
	"testing"
	"time"
)

func TestLimitesAdmiten(t *testing.T) {
	for _, c := range []struct {
		key  string
		n    int
		vale bool
	}{
		{Web, 60, true}, {Web, 59, false}, {Web, 0, false}, {Web, Max, true}, {Web, Max + 1, false},
		{Token, 30, true}, {Token, 0, false}, {Account, 60, true}, {Account, 0, false},
		{Anonymous, 1, true}, {Anonymous, 0, false},
		{OrgAgents, 0, true}, {OrgAgents, 29, false}, {OrgAgents, 30, true},
		{Org, 0, true}, {MCP, 0, true}, {MCP, -1, false},
	} {
		l, ok := Find(c.key)
		if !ok {
			t.Fatalf("no existe %q", c.key)
		}
		if err := l.Check(c.n); (err == nil) != c.vale {
			t.Errorf("%s=%d: %v", c.key, c.n, err)
		}
	}
	if _, ok := Find("nada"); ok {
		t.Error("una clave que no existe no es un límite")
	}
}

func TestLoPuestoSustituyeALaConfiguracion(t *testing.T) {
	out := Statuses(Configured(600, 60, 6000, 0), map[string]int{Token: 100, OrgAgents: 0})
	if len(out) != len(All) {
		t.Fatalf("faltan límites: %d", len(out))
	}
	for _, s := range out {
		switch s.Key {
		case Token:
			if s.Effective != 100 || s.Configured != 600 || s.Override == nil {
				t.Errorf("token: %+v", s)
			}
		case OrgAgents:
			if s.Effective != 0 || s.Override == nil {
				t.Errorf("org_agents: %+v", s)
			}
		case Web:
			if s.Effective != DefaultWeb || s.Override != nil {
				t.Errorf("web: %+v", s)
			}
		}
	}
}

func TestValorSinBase(t *testing.T) {
	var nada *Live
	if nada.Value(Web, 600) != 600 {
		t.Error("sin Live rige lo configurado")
	}
	// Con lo leído todavía fresco no se consulta la base (db nil).
	l := &Live{now: time.Now, next: time.Now().Add(time.Hour), vals: map[string]int{Web: 90}}
	if l.Value(Web, 600) != 90 || l.Value(Token, 600) != 600 {
		t.Error("lo puesto sustituye solo a su clave")
	}
}
