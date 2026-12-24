package web_test

import (
	"net/http"
	"regexp"
	"strings"
	"testing"

	"jighub/internal/config"
)

// reKbd son los nombres de tecla de la ayuda de atajos, que va en todas las páginas: una flecha ahí es la tecla.
var reKbd = regexp.MustCompile(`<kbd>[^<]*</kbd>`)

// «Empieza aquí» sale en la nube con jig abierto por red: con los valores de la instalación, sin huecos, sin ofrecer formas de
// entrar apagadas y con todos sus enlaces vivos.
func TestAyudaEmpiezaAqui(t *testing.T) {
	const page = "/ayuda/empieza-aqui"
	open := func(c *config.Config) {
		c.JigdPublicURL, c.Signup, c.SMTP, c.OpenOrgs = "https://jigd.ejemplo.com", "open", true, true
		c.LandMaxMB, c.MaxFiles = 128, 20000
	}
	e := newCloudEnv(t, open, func(c *config.Config) { c.GitHub = config.OAuthApp{ClientID: "id", ClientSecret: "secreto"} })
	b := expect(t, e.get(t, page), 200, "Empieza aquí", "Si te invitaron a un proyecto que ya existe", "Me encargo", "Continuar con GitHub", "Mandarme un código", "Voy a subir un repositorio que ya tengo",
		"jig login https://jigd.ejemplo.com", "jig push https://jigd.ejemplo.com mi-usuario.mi-proyecto --dry-run", "git upload . --project mi-usuario.mi-proyecto", "export JIG_AGENT=mi-agente",
		"los archivos de más de 10 MB no entran", "admite hasta 20 000 archivos", "5 GB en total")
	if strings.Contains(b, "{{") || strings.ContainsAny(reKbd.ReplaceAllString(b, ""), "—→⟶➜") || strings.Contains(b, "Continuar con Google") {
		t.Errorf("la guía tiene huecos sin rellenar, flechas o rayas, u ofrece Google sin tenerlo")
	}
	for _, m := range reHref.FindAllStringSubmatch(b, -1) {
		if strings.HasPrefix(m[1], "/static/") {
			continue
		}
		if w := e.get(t, m[1]); w.Code == http.StatusNotFound || w.Code >= 500 {
			t.Errorf("enlace roto en la guía: %s da %d", m[1], w.Code)
		}
	}
	expect(t, e.get(t, "/ayuda"), 200, `href="`+page+`"`)
	if strings.Contains(b, "/jh/install.sh") {
		t.Error("sin JIGHUB_JH la guía no ofrece instalar jh")
	}
	t.Setenv("JIGHUB_JH", "true")
	withJH := newCloudEnv(t, open)
	expect(t, withJH.get(t, page), 200, "/jh/install.sh", "jh subir .", "jh agente conectar", "wsl --install", "Crear proyectos nuevos vacíos")

	// Sin proveedores ni registro abierto, solo la invitación.
	inv := newCloudEnv(t, func(c *config.Config) { c.JigdPublicURL, c.Signup = "https://jigd.ejemplo.com", "invite" })
	ib := expect(t, inv.get(t, page), 200, "con invitación")
	for _, off := range []string{"GitHub</strong>", "Mandarme un código", "MB por subida", ":::"} {
		if strings.Contains(ib, off) {
			t.Errorf("con invitación y sin nada más, la guía no dice %q", off)
		}
	}
}
