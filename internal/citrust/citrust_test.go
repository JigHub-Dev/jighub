package citrust

import (
	"strings"
	"testing"
	"time"

	"jighub/internal/authz"
)

func TestPatronesPeligrosos(t *testing.T) {
	for _, p := range []string{"", "*", "**", "re*", "repo:*", "repo:acme*", "repo:acme-*", "repo:*/app", "repo:acme/*/x", "repo:acme/**", "a b", "repo:acme/\n", strings.Repeat("a", 300)} {
		if err := CheckPattern(KindCustom, "sub", p); err == nil {
			t.Errorf("el patrón %q debería rechazarse", p)
		}
	}
	for _, p := range []string{"repo:acme/app:ref:refs/heads/main", "repo:acme/*", "project_path:grupo/sub/*", "https://ci.example.com/job/*", "producción"} {
		if err := CheckPattern(KindCustom, "sub", p); err != nil {
			t.Errorf("el patrón %q debería valer: %v", p, err)
		}
	}
	// En los emisores conocidos, un prefijo del sub fija al menos el dueño.
	if err := CheckPattern(KindGitHub, "sub", "repo:*"); err == nil {
		t.Error("repo:* es demasiado ancho")
	}
	if err := CheckPattern(KindGitHub, "sub", "xxxxxx:acme/*"); err == nil {
		t.Error("un prefijo de GitHub empieza por repo:<dueño>/")
	}
	if err := CheckPattern(KindGitHub, "sub", "repo:acme/*"); err != nil {
		t.Error(err)
	}
	if err := CheckPattern(KindGitHub, "sub", "algo-exacto"); err != nil {
		t.Error("un sub exacto vale tal cual (los emisores pueden personalizarlo)")
	}
	if err := CheckPattern(KindGitLab, "sub", "project_path:acme/*"); err != nil {
		t.Error(err)
	}
	if err := CheckPattern(KindGitLab, "sub", "project_path:*"); err == nil {
		t.Error("project_path:* es demasiado ancho")
	}
}

func TestMatchPattern(t *testing.T) {
	cases := []struct {
		pat, val string
		want     bool
	}{
		{"repo:acme/app:ref:refs/heads/main", "repo:acme/app:ref:refs/heads/main", true},
		{"repo:acme/app:ref:refs/heads/main", "repo:acme/app:ref:refs/heads/main2", false},
		{"repo:acme/*", "repo:acme/app:ref:refs/heads/main", true},
		{"repo:acme/*", "repo:acme-evil/app", false}, // el prefijo acaba en «/»: no casa con nombres que solo empiezan igual
		{"repo:acme/*", "repo:acme", false},
		{"repo:acme/*", "", false},
	}
	for _, c := range cases {
		if got := MatchPattern(c.pat, c.val); got != c.want {
			t.Errorf("MatchPattern(%q, %q) = %v", c.pat, c.val, got)
		}
	}
}

func TestParseYCondiciones(t *testing.T) {
	c, err := Parse(KindGitHub, "repo:acme/app:ref:refs/heads/main\nrepo:acme/app:environment:prod\n\n", "repository_owner = acme\nenvironment = prod\nenvironment = stage")
	if err != nil {
		t.Fatal(err)
	}
	if len(c["sub"]) != 2 || len(c["environment"]) != 2 || len(c["repository_owner"]) != 1 {
		t.Fatalf("condiciones: %v", c)
	}
	claims := map[string]any{"sub": "repo:acme/app:environment:prod", "repository_owner": "acme", "environment": "stage"}
	if !c.Match(claims) {
		t.Error("debería casar: un sub alternativo y un environment alternativo")
	}
	for name, mut := range map[string]func(map[string]any){
		"otro sub":           func(m map[string]any) { m["sub"] = "repo:acme/otra:environment:prod" },
		"otro dueño":         func(m map[string]any) { m["repository_owner"] = "evil" },
		"claim ausente":      func(m map[string]any) { delete(m, "environment") },
		"claim de otro tipo": func(m map[string]any) { m["environment"] = []any{"prod"} },
		"sub vacío":          func(m map[string]any) { m["sub"] = "" },
	} {
		cp := map[string]any{}
		for k, v := range claims {
			cp[k] = v
		}
		mut(cp)
		if c.Match(cp) {
			t.Errorf("%s: no debería casar", name)
		}
	}
	if got := c.Failing(map[string]any{"sub": "repo:acme/app:environment:prod", "repository_owner": "evil", "environment": "prod"}); len(got) != 1 || got[0] != "repository_owner" {
		t.Errorf("Failing: %v", got)
	}
	sub, extra := c.Lines()
	if !strings.Contains(sub, "repo:acme/app:environment:prod") || !strings.Contains(extra, "environment = stage") {
		t.Errorf("Lines: %q %q", sub, extra)
	}
	for name, in := range map[string][2]string{
		"sin sub":              {"", "environment = prod"},
		"claim reservado":      {"repo:acme/app", "exp = 1"},
		"claim con mayúsculas": {"repo:acme/app", "Environment = prod"},
		"condición sin igual":  {"repo:acme/app", "environment"},
		"patrón vacío":         {"repo:acme/app", "environment ="},
		"comodín suelto extra": {"repo:acme/app", "environment = *"},
		"demasiados patrones":  {strings.Repeat("repo:acme/app\n", 11), ""},
	} {
		if _, err := Parse(KindCustom, in[0], in[1]); err == nil {
			t.Errorf("%s: debería rechazarse", name)
		}
	}
	if (Conditions{}).Match(map[string]any{"sub": "x"}) {
		t.Error("sin condiciones nunca casa")
	}
}

func TestPermisosYDuracion(t *testing.T) {
	got, err := NormalizePermissions([]authz.Action{authz.ProjectLand, authz.ProjectRead, authz.ProjectRead})
	if err != nil || strings.Join(got, ",") != "project.land,project.read" {
		t.Errorf("permisos: %v %v", got, err)
	}
	for _, bad := range []authz.Action{authz.ProjectApprove, authz.ProjectSettings, authz.OrgProjectCreate, authz.OrgRead, authz.UserRead, authz.ProjectAccess, "project.nada"} {
		if _, err := NormalizePermissions([]authz.Action{authz.ProjectRead, bad}); err == nil {
			t.Errorf("%s no puede darlo una política de CI", bad)
		}
	}
	if _, err := NormalizePermissions(nil); err == nil {
		t.Error("al menos un permiso")
	}
	// Lo que el canje no convierte en nada no se puede pedir en una política nueva, y el mensaje dice la salida.
	for _, none := range []authz.Action{authz.ProjectComment, authz.ProjectChecks, authz.ProjectDeploy} {
		_, err := NormalizePermissions([]authz.Action{authz.ProjectRead, none})
		if err == nil || !strings.Contains(err.Error(), "token del agente") {
			t.Errorf("%s: se esperaba el rechazo con la salida, fue %v", none, err)
		}
		// Las políticas que ya lo tienen siguen igual: el canje lo sigue reconociendo.
		if !IsGrantable(none) {
			t.Errorf("%s debe seguir reconocido en las políticas que ya lo tienen", none)
		}
	}
	for _, o := range Offered {
		if !IsGrantable(o) {
			t.Errorf("%s se ofrece pero el canje no lo reconoce", o)
		}
	}
	for _, g := range Grantable {
		if !authz.IsTokenGrantable(g) {
			t.Errorf("%s debe ser un permiso de token válido", g)
		}
	}
	if d, err := ClampTTL(0); err != nil || d != 5*time.Minute {
		t.Errorf("por defecto: %v %v", d, err)
	}
	for _, s := range []int{59, 301, 900, -5} {
		if _, err := ClampTTL(s); err == nil {
			t.Errorf("%d s debería rechazarse", s)
		}
	}
	if d, err := ClampTTL(120); err != nil || d != 2*time.Minute {
		t.Errorf("120 s: %v %v", d, err)
	}
	if MaxTTL > 15*time.Minute {
		t.Error("el máximo no pasa de 15 minutos")
	}
}

func TestEmisores(t *testing.T) {
	if KindOf(GitHubIssuer) != KindGitHub || KindOf(GitHubIssuer+"/") != KindGitHub || KindOf(GitLabIssuer) != KindGitLab || KindOf("https://ci.example.com") != KindCustom {
		t.Error("clasificación de emisores")
	}
	if _, ok := KnownByKey("github"); !ok {
		t.Error("github es un emisor conocido")
	}
	if _, ok := KnownByKey("custom"); ok {
		t.Error("custom lleva su propia dirección")
	}
	if CheckAudience("") == nil || CheckAudience("a b") == nil || CheckAudience("https://hub.example.com") != nil {
		t.Error("audiencia")
	}
}
