package diseno

import "testing"

// Nada sale del sitio sin pasar por /enlace, se escriba como se escriba.
func TestEnlaces(t *testing.T) {
	r := Rules{Host: "jighub.dev", Reserved: []string{"api", "oauth", "sso"}}
	for _, c := range []struct{ in, want string }{ // want "" es «no se admite»
		{"#arriba", "#arriba"},
		{"/u/ana", "/u/ana"},
		{"/u/ana?pestana=proyectos&x=1", "/u/ana?pestana=proyectos"},
		{"/equipo/jig/", "/equipo/jig/"},
		{"https://jighub.dev/equipo/jig", "/equipo/jig"},
		{"HTTPS://JIGHUB.DEV/equipo/jig", "/equipo/jig"},
		{"https://otro.example/x", "/enlace?u=https%3A%2F%2Fotro.example%2Fx"},
		{"//otro.example/x", "/enlace?u=https%3A%2F%2Fotro.example%2Fx"},
		{"///otro.example/x", "/enlace?u=https%3A%2F%2Fotro.example%2Fx"},
		{"////otro.example", "/enlace?u=https%3A%2F%2Fotro.example"},
		{"https://jighub.dev.otro.example/x", "/enlace?u=https%3A%2F%2Fjighub.dev.otro.example%2Fx"},
		// El nombre de jighub escrito de otra manera no es «otro sitio»: no se enlaza.
		{"https://jighub.dev:8443/x", ""},
		{"https://jighub.dev:443/oauth/authorize", ""},
		{"https://jighub.dev./oauth/authorize", ""},
		{"https://ｊｉｇｈｕｂ.dev/oauth/authorize", ""},
		// Un nombre con letras de otro alfabeto se ve como lo que es.
		{"https://gіthub.com/x", "/enlace?u=https%3A%2F%2Fxn--gthub-n2e.com%2Fx"},
		// El contenido crudo de un proyecto no se enlaza.
		{"/equipo/jig/crudo/@1/falso.svg", ""},
		{"https://jighub.dev/equipo/jig/crudo/falso.svg", ""},
		{"/equipo/jig/%63rudo/falso.svg", ""},
		// Ni las rutas de archivos del marco.
		{"/u/ana/diseno-readme/@1/falso.svg", ""},
		{"/u/ana/%64iseno-readme/falso.svg", ""},
		{"https://jighub.dev/u/ana/diseno-web?u=x", ""},
		{"https://jighub.dev//otro.example", ""},
		{"https://jighub.dev///otro.example", ""},
		{"https://jighub.dev@otro.example/x", ""},
		{"https://ana:clave@jighub.dev/x", ""},
		{"//jighub.dev@otro.example", ""},
		{"///jighub.dev@otro.example", ""},
		{`/\otro.example`, ""},
		{`\\otro.example`, ""},
		{`https://jighub.dev\@otro.example`, ""},
		{"/\t/otro.example", ""},
		{"/\n/otro.example", ""},
		{"/%5C/otro.example", ""},
		{"/%09/otro.example", ""},
		{"/%2F/otro.example", ""},
		{"/equipo//jig", ""},
		{"/equipo/../oauth/authorize", ""},
		{"/equipo/%2e%2e/oauth/authorize", ""},
		{"https:/otro.example", ""},
		{"https:///otro.example", ""},
		{"https:otro.example", ""},
		{"javascript:alert(1)", ""},
		{"/oauth/authorize", ""},
		{"/", ""},
		{"//", ""},
	} {
		got, _, ok := r.Link(c.in)
		if !ok {
			got = ""
		}
		if got != c.want {
			t.Errorf("%q: %q, quería %q", c.in, got, c.want)
		}
	}
}
