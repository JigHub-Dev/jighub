package web_test

import (
	"net/url"
	"testing"
)

// La página de un issue enseña en qué tableros está.
func TestPanelDeTablerosEnElIssue(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.get(t, "/equipo/jig/tronco")
	e.post(t, "/equipo/jig/issues", url.Values{"titulo": {"Red"}, "body": {"x"}}, nil)
	e.post(t, "/equipo/tableros", url.Values{"titulo": {"Plan de red"}, "visibilidad": {"internal"}}, nil)
	e.post(t, "/equipo/tableros/1/items", url.Values{"refs": {"jig#1"}}, nil)
	expect(t, e.get(t, "/equipo/jig/issues/1"), 200, `id="tableros"`, "Plan de red")
}
