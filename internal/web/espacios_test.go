package web_test

import (
	"context"
	"net/url"
	"strings"
	"sync"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/store"
)

func TestEspaciosElAltaCreaElPersonal(t *testing.T) {
	p := newPuerta(t, "open", true, true)
	p.signUp(t, "ana@example.com", "ana")
	ana := mustUser(t, p.env, "ana")
	// Sin permiso para que las personas creen organizaciones (instalación de empresa) no hay espacio propio.
	if n := p.cuenta(t, `SELECT count(*) FROM org_origins WHERE created_by = $1`, ana.ID); n != 0 {
		t.Fatalf("instalación de empresa: %d espacios", n)
	}
}

func TestEspaciosLimiteDeOrganizacionesGratis(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	e := &env{pl: pool}
	svc := accounts.New(pool, authz.New(q))
	svc.OpenOrgCreation, svc.FreeOrgs = true, 1
	ana, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	caller := accounts.Caller{Actor: authz.ActorOf(ana)}
	if err := svc.CreatePersonalSpace(ctx, ana, "203.0.113.1"); err != nil {
		t.Fatal(err)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM organizations o JOIN org_origins g ON g.organization_id = o.id WHERE o.slug = 'ana' AND o.private AND g.personal`); n != 1 {
		t.Fatalf("espacio personal privado: %d", n)
	}
	// Varias altas a la vez: solo una pasa.
	var wg sync.WaitGroup
	errs := make([]error, 6)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = svc.CreateOrg(ctx, caller, "ana-equipo-"+string(rune('a'+i)), "", true)
		}()
	}
	wg.Wait()
	ok := 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case !strings.Contains(err.Error(), "máximo por persona") || !strings.Contains(err.Error(), "borrarla"):
			t.Errorf("error inesperado: %v", err)
		}
	}
	if ok != 1 {
		t.Fatalf("se crearon %d organizaciones gratis con un límite de 1", ok)
	}
	// Las de pago no cuentan.
	if _, err := pool.Exec(ctx, `UPDATE org_subscriptions SET plan_key = 'equipo' WHERE org_id IN (SELECT organization_id FROM org_origins WHERE NOT personal)`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO org_subscriptions (org_id, plan_key, status) SELECT organization_id, 'equipo', 'activa' FROM org_origins WHERE NOT personal ON CONFLICT (org_id) DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateOrg(ctx, caller, "segunda", "", true); err != nil {
		t.Fatalf("con la primera de pago cabe otra gratis: %v", err)
	}
	if _, err := svc.CreateOrg(ctx, caller, "tercera", "", true); err == nil {
		t.Fatal("la tercera no cabe")
	}
	// Nadie se hace pasar por la instalación ni por otra persona.
	if _, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "maria-lopez", DisplayName: "M"}); err != nil {
		t.Fatal(err)
	}
	svc.FreeOrgs = 0
	for _, slug := range []string{"soporte", "marialopez", "maria-lopez", "jighub"} {
		if _, err := svc.CreateOrg(ctx, caller, slug, "", true); err == nil {
			t.Errorf("%q se pudo crear", slug)
		}
	}
	// Quien administra no tiene límite; sin límite configurado, nadie lo tiene.
	if _, err := svc.CreateOrg(ctx, caller, "cuarta", "", true); err != nil {
		t.Fatalf("sin límite: %v", err)
	}
}

// Lo primero que ve un amigo en la nube: crear un proyecto en su espacio, sin comandos que no puede ejecutar. Traer de git solo
// se ofrece con jig abierto por red, y aquí no lo está.
func TestEspaciosPrimerosPasosEnLaNube(t *testing.T) {
	e := newCloudEnv(t)
	e.withOnboarding(t)
	ctx := context.Background()
	if _, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "dueno", DisplayName: "Dueño"}); err != nil {
		t.Fatal(err)
	}
	luz, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "luz", DisplayName: "Luz"})
	if err != nil {
		t.Fatal(err)
	}
	svc := accounts.New(e.pool(t), authz.New(e.q.(*store.Queries)))
	svc.OpenOrgCreation = true
	if err := svc.CreatePersonalSpace(ctx, luz, ""); err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, luz.ID)
	b := expect(t, e.get(t, "/bienvenida"), 200, "Tu primer proyecto", "Crea un proyecto", `href="/nuevo"`, "desde la web", "Conecta un agente", `href="/ajustes/conectar"`)
	if strings.Contains(b, "jig land") || strings.Contains(b, "Conectar jig") || strings.Contains(b, "Crea tu organización") || strings.Contains(b, "Traer de git") {
		t.Errorf("en la nube no se piden comandos ni otra organización")
	}
	expect(t, e.get(t, "/nuevo"), 200, `value="luz"`)
	w := e.cpost(t, "/nuevo", url.Values{"org": {"luz"}, "nombre": {"web"}, "visibilidad": {"private"}, "plantilla": {"vacio"}, "readme": {"1"}})
	loc := w.Header().Get("Location")
	if !strings.Contains(loc, "/luz/web") {
		t.Fatalf("crear en el espacio propio: %d %q %.400s", w.Code, loc, w.Body.String())
	}
	b = expect(t, e.get(t, loc), 200, "Qué puedes hacer ahora", "Anota un issue", `href="/ajustes/conectar?proyecto=luz%2Fweb"`)
	if strings.Contains(b, "jig start") || strings.Contains(b, "git clone") {
		t.Errorf("la página del proyecto nuevo promete trabajar desde otra máquina")
	}
}

// En una instalación propia, quien puede crear sin ser dueño de ninguna organización (en su espacio, o como mantenedor) ve el
// paso de crear su primer proyecto; quien no puede crear, no.
func TestEspaciosPrimerosPasosEnInstalacionPropia(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		nombre, rol      string
		abiertas, ofrece bool
	}{
		{"espacio propio", "", true, true},
		{"mantenedor", "maintainer", false, true},
		{"contribuidor", "contributor", false, false},
		{"sin organización", "", false, false},
	} {
		t.Run(c.nombre, func(t *testing.T) {
			e := newEnv(t, func(cfg *config.Config) { cfg.OpenOrgs = c.abiertas })
			luz, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "luz", DisplayName: "Luz"})
			if err != nil {
				t.Fatal(err)
			}
			if c.rol != "" {
				org, err := e.q.GetOrgBySlug(ctx, "equipo")
				if err != nil {
					t.Fatal(err)
				}
				if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: luz.ID, Role: c.rol}); err != nil {
					t.Fatal(err)
				}
			}
			e.sessionFor(t, luz.ID)
			b := expect(t, e.get(t, "/bienvenida"), 200)
			// El grupo, no el botón: con un proyecto ya en la organización el paso sale hecho y sin botón.
			if got := strings.Contains(b, "Tu primer proyecto"); got != c.ofrece {
				t.Errorf("ofrece crear = %v, se esperaba %v", got, c.ofrece)
			}
			if c.abiertas && !strings.Contains(b, `href="/nuevo"`) {
				t.Error("con su espacio vacío, falta el botón de crear")
			}
		})
	}
}
