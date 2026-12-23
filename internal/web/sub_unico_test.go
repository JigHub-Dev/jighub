package web_test

import (
	"context"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// jigd conoce a quien llama solo por el `sub`: dos runners (de la misma o de otra organización, aunque se llamen igual, o
// vueltos a registrar con la misma clave) nunca comparten `sub`, ni un runner con una cuenta.
func TestElSubDeUnRunnerNoSeRepite(t *testing.T) {
	e := newDeviceEnv(t)
	e.role(t, "ana", e.secreto, "maintainer")
	if err := e.q.AddOrgMember(context.Background(), store.AddOrgMemberParams{OrgID: e.acme.ID, UserID: mustUser(t, e.env, "ana").ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	seen := map[string]string{}
	issue := func(what, client, ip string, m maquina, form url.Values) (string, string) {
		t.Helper()
		device, user := e.begin(t, m, client)
		form.Set("user_code", user)
		expect(t, e.cpost(t, "/dispositivo/aprobar", form), 200)
		got, out := e.poll(t, m, client, device)
		if got != 200 {
			t.Fatalf("%s: %d %v", what, got, out)
		}
		sub, _ := jwtClaims(t, out)["sub"].(string)
		refresh, _ := out["refresh_token"].(string)
		got, out = e.refresh(t, m, client, refresh)
		if got != 200 || jwtClaims(t, out)["sub"] != sub {
			t.Fatalf("%s: al renovar cambia el sub %q: %d %v", what, sub, got, out)
		}
		t.Logf("%s: sub = %s", what, sub)
		if other, dup := seen[sub]; dup {
			t.Errorf("%s repite el sub de %s: %s", what, other, sub)
		}
		seen[sub] = what
		refresh, _ = out["refresh_token"].(string)
		return sub, refresh
	}
	runner := func(what, ip string, m maquina, project store.Project) (string, string) {
		return issue(what, "jig-runner", ip, m, url.Values{"nombre": {"mini"}, "proyecto": {project.ID.String()}})
	}
	m1, m2 := nuevaMaquina(t, "203.0.113.40"), nuevaMaquina(t, "203.0.113.41")
	first, refresh := runner("runner «mini» de equipo", m1.ip, m1, e.jig)
	runner("runner «mini» de acme", m2.ip, m2, e.secreto)

	// Borrarlo y volver a registrarlo con el mismo nombre y la misma clave.
	id := strings.TrimPrefix(first, "runner:")
	e.cpost(t, "/ajustes/maquinas/runners/"+id+"/revocar", url.Values{})
	got, out := e.refresh(t, m1, "jig-runner", refresh)
	want(t, got, out, 400, "invalid_grant")
	runner("runner «mini» de equipo, registrado otra vez", m1.ip, m1, e.jig)

	// Una persona: su sub es su nombre, y ningún nombre puede llevar «:».
	m3 := nuevaMaquina(t, "203.0.113.42")
	person, _ := issue("la persona ana", "jig", m3.ip, m3, url.Values{"alcance": {"todo"}})
	if person != "ana" {
		t.Errorf("sub de la persona: %q", person)
	}
	for _, name := range []string{first, "runner:x", "jighub"} {
		if err := accounts.CheckNewHandle(context.Background(), e.q, name); err == nil {
			t.Errorf("se puede elegir el nombre %q", name)
		}
	}
	for _, kind := range []string{"person", "agent"} {
		if _, err := e.pl.Exec(context.Background(), `INSERT INTO users (handle, display_name, kind) VALUES ($1, 'x', $2)`, first, kind); err == nil || !strings.Contains(err.Error(), "users_handle_format") {
			t.Errorf("cuenta %s llamada %q: %v", kind, first, err)
		}
	}
}

// El `sub` de una persona o de un agente es su nombre: quien lo tomara después heredaría en jig sus carpetas y lo que se le
// concedió. (El nombre de una organización no es `sub` de nadie.) Borrar la cuenta corta lo vivo y retira los nombres.
func TestElNombreDeUnaCuentaBorradaNoPasaAOtra(t *testing.T) {
	e := newDeviceEnv(t)
	ctx := context.Background()
	svc := accounts.New(e.pl, authz.New(e.q.(*store.Queries)))
	m := nuevaMaquina(t, "203.0.113.50")
	e.as(t, "beto")
	device, user := e.begin(t, m, "jig")
	expect(t, e.cpost(t, "/dispositivo/aprobar", url.Values{"user_code": {user}, "alcance": {"todo"}}), 200, "Máquina conectada")
	got, out := e.poll(t, m, "jig", device)
	if got != 200 || jwtClaims(t, out)["sub"] != "beto" {
		t.Fatalf("antes de borrarse: %d %v", got, out)
	}
	caller := accounts.Caller{Actor: authz.ActorOf(mustUser(t, e.env, "beto"))}
	if _, err := svc.CreateAgent(ctx, caller, accounts.AgentInput{Handle: "beto-bot"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CloseAccount(ctx, caller, accounts.ClosingInput{Typed: "beto", InstanceOrg: e.equipo.ID}); err != nil {
		t.Fatal(err)
	}
	got, out = e.refresh(t, m, "jig", out["refresh_token"].(string))
	want(t, got, out, 400, "invalid_grant")
	for _, name := range []string{"beto", "beto-bot"} {
		if err := accounts.CheckNewHandle(ctx, e.q, name); err == nil {
			t.Errorf("se puede volver a elegir %q", name)
		}
		// La base lo rechaza venga de donde venga el alta (registro, agente, SSO o SCIM).
		for _, kind := range []string{"person", "agent"} {
			if _, err := e.pl.Exec(ctx, `INSERT INTO users (handle, display_name, kind) VALUES ($1, 'x', $2)`, name, kind); err == nil || !strings.Contains(err.Error(), "no se puede usar") {
				t.Errorf("cuenta %s llamada %q: %v", kind, name, err)
			}
		}
	}
}

// El nombre de alguien en lo ya escrito no cambia salvo que se dé de baja o se renombre él, y la fila de la cuenta nunca se
// borra. La base retira el nombre de las bajas (jighub_nombre_retirado) y reserva el de antes de un cambio (renamed_names,
// que solo escribe RenameAccount): si esta prueba falla, hay una vía nueva que puede dejar libre un nombre o cambiárselo a
// otro, y antes de admitirla aquí la base tiene que retirar el antiguo.
func TestElNombreDeUnaCuentaSoloCambiaPorSuBajaOSuRenombrado(t *testing.T) {
	statement := regexp.MustCompile("(?i)\\b(update\\s+(only\\s+)?(public\\.)?users\\b|insert\\s+into\\s+(public\\.)?users\\b[^;`]*?\\bdo\\s+update\\b)[^;`]*")
	where := regexp.MustCompile(`(?i)\bwhere\b`)
	handle := regexp.MustCompile(`(?i)\bhandle\b`)
	removal := regexp.MustCompile(`(?i)\bdelete\s+from\s+(only\s+)?(public\.)?users\b`)
	// La consulta del cambio de nombre solo la llama RenameAccount, que renombra la cuenta de quien lo pide.
	rename := regexp.MustCompile(`\.(RenameUserHandle|RenameSignatures)\b`)
	// Vaciar un perfil copia el nombre de cuenta al nombre visible: lo lee, no lo cambia.
	read := regexp.MustCompile(`(?i)\bdisplay_name\s*=\s*handle\b`)
	var found []string
	for _, root := range []string{"../../internal", "../../cmd", "../../migrations"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			generated := strings.HasSuffix(path, ".sql.go") || strings.HasSuffix(path, "_test.go")
			if err != nil || d.IsDir() || generated || (filepath.Ext(path) != ".sql" && filepath.Ext(path) != ".go") {
				return err
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, st := range statement.FindAllString(string(src), -1) {
				if cuts := where.FindAllStringIndex(st, -1); cuts != nil {
					st = st[:cuts[len(cuts)-1][0]]
				}
				if handle.MatchString(read.ReplaceAllString(st, "display_name =")) {
					found = append(found, "cambia el nombre: "+path)
				}
			}
			for range removal.FindAll(src, -1) {
				found = append(found, "borra la cuenta: "+path)
			}
			for _, m := range rename.FindAllSubmatch(src, -1) {
				found = append(found, "llama a "+string(m[1])+": "+path)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	want := []string{
		"llama a RenameUserHandle: ../../internal/accounts/renombrar.go",
		"llama a RenameSignatures: ../../internal/accounts/renombrar.go",
		"cambia el nombre: ../../internal/store/queries/baja.sql",
		"cambia el nombre: ../../internal/store/queries/renombrar.sql",
	}
	if !slices.Equal(found, want) {
		t.Errorf("vías que cambian o liberan un nombre de cuenta: %q", found)
	}
}
