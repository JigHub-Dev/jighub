package fuentes_test

// Lo que quien pregunta no puede leer no sale ni se cuenta, y a quien no es miembro no le llega ninguna clave por ningún campo.
// Paquete aparte porque internal/intentos importa fuentes. Van con el detector de verdad (claves.Marcar).

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/claves"
	"jighub/internal/dbtest"
	"jighub/internal/fuentes"
	"jighub/internal/intentos"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/tapado"
)

const (
	titleMax = 200
	textMax  = 600
)

// secret tiene forma de clave de verdad: a las que parecen escritas a mano (pocos caracteres) el detector no las tapa.
var secret = "ghp_" + "k9Qm2Vx7Tp4Rw8Zs1Nf6Bd3Hj5Lc0Ga2Ye7U"

// leaks dice si s lleva la clave o un trozo reconocible de ella.
func leaks(s string) bool { return strings.Contains(s, "ghp_") || strings.Contains(s, "k9Qm") }

func of(name string, err error, list ...fuentes.Fuente) fuentes.Proveedor {
	return fuentes.Proveedor{Nombre: name, Buscar: func(context.Context, fuentes.Consulta, []fuentes.Fuente) ([]fuentes.Fuente, error) {
		return append([]fuentes.Fuente(nil), list...), err
	}}
}

// asked es una consulta, su contexto para quien no es miembro y el de quien sí.
func asked(t *testing.T) (c fuentes.Consulta, outsider, member context.Context) {
	t.Helper()
	tapado.Registrar(claves.Marcar)
	if leaks(claves.Marcar(secret)) {
		t.Fatal("el detector no ve la clave de la prueba: lo de abajo no probaría nada")
	}
	c.Project.ID = uuid.New()
	id := c.Project.ID
	outsider = tapado.ConFuera(context.Background(), func(_ context.Context, p uuid.UUID) bool { return p == id })
	member = tapado.ConFuera(context.Background(), func(context.Context, uuid.UUID) bool { return false })
	return c, outsider, member
}

func gather(t *testing.T, ctx context.Context, c fuentes.Consulta, providers ...fuentes.Proveedor) fuentes.Respuesta {
	t.Helper()
	res, err := fuentes.Reunir(ctx, c, providers...)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// fields son todos los textos de una fuente.
func fields(f fuentes.Fuente) map[string]string {
	return map[string]string{"Ref": f.Ref, "Titulo": f.Titulo, "Texto": f.Texto, "Autor": f.Autor, "URL": f.URL}
}

func TestNingunCampoLlevaClaveAQuienNoEsMiembro(t *testing.T) {
	c, outsider, member := asked(t)
	source := fuentes.Fuente{Clase: fuentes.Doc, Ref: "docs/" + secret + ".md", Titulo: "usa " + secret, Texto: "antes\n" + secret + "\ndespués",
		Autor: "bot " + secret, URL: "/acme/p/archivo/docs/" + secret + ".md"}
	// También lo que llega con un proveedor que se quedó a medias.
	for _, err := range []error{nil, fmt.Errorf("tope: %w", fuentes.ErrParcial)} {
		res := gather(t, outsider, c, of("docs", err, source))
		if len(res.Fuentes) != 1 {
			t.Fatalf("tapado no es quitar: %+v", res.Fuentes)
		}
		for name, value := range fields(res.Fuentes[0]) {
			if leaks(value) {
				t.Errorf("%s salió con la clave: %q (proveedor: %v)", name, value, err)
			}
		}
	}
	for name, value := range fields(gather(t, member, c, of("docs", nil, source)).Fuentes[0]) {
		if !strings.Contains(value, secret) {
			t.Errorf("a un miembro no se le tapa %s: %q", name, value)
		}
	}
}

func TestLaClaveEnElBordeDelRecorteNoDejaTrozos(t *testing.T) {
	c, outsider, _ := asked(t)
	for _, field := range []struct {
		name string
		max  int
	}{{"Titulo", titleMax}, {"Texto", textMax}} {
		// La clave empieza en cada posición alrededor del corte.
		for at := field.max - len(secret) - 4; at <= field.max+1; at++ {
			text := strings.Repeat(".", at-1) + " " + secret + " " + strings.Repeat("z", 60)
			f := gather(t, outsider, c, of("x", nil, fuentes.Fuente{Ref: "@1", Titulo: text, Texto: text})).Fuentes[0]
			got := fields(f)[field.name]
			if leaks(got) || strings.Contains(got, "ghp") {
				t.Errorf("%s con la clave en %d: %q", field.name, at, got[len(got)-20:])
			}
			if len(got) > field.max || !utf8.ValidString(got) {
				t.Errorf("%s con la clave en %d: mal recortado, %d bytes", field.name, at, len(got))
			}
		}
	}
}

func TestLosRepetidosNoCuentanNiSeConfundenAlTapar(t *testing.T) {
	c, outsider, _ := asked(t)
	var many []fuentes.Fuente
	for i := range fuentes.Max {
		many = append(many, fuentes.Fuente{Clase: fuentes.Cambio, Ref: fmt.Sprintf("@%d", i+1)})
	}
	res := gather(t, outsider, c, of("a", nil, many...), of("b", nil, many...))
	if len(res.Fuentes) != fuentes.Max || len(res.Parcial) != 0 {
		t.Errorf("lo repetido no cuenta para el tope: %d fuentes, parcial %v", len(res.Fuentes), res.Parcial)
	}
	// Dos rutas que tapadas se leen igual siguen siendo dos cosas.
	other := "ghp_" + "m3Kd8Wq1Sx6Lb9Tn4Pv7Ch2Jr5Gz0Fy3Ea8U"
	two := gather(t, outsider, c,
		of("a", nil, fuentes.Fuente{Clase: fuentes.Doc, Ref: "docs/" + secret}),
		of("b", nil, fuentes.Fuente{Clase: fuentes.Doc, Ref: "docs/" + other}))
	if len(two.Fuentes) != 2 {
		t.Errorf("al tapar se perdió una fuente: %+v", two.Fuentes)
	}
}

type attempts struct {
	list []fuentes.Intento
	err  error
}

func (a attempts) En(context.Context, fuentes.ConsultaIntentos) ([]fuentes.Intento, error) {
	return a.list, a.err
}

func TestUnFalloNoDevuelveTextoSinTapar(t *testing.T) {
	c, outsider, _ := asked(t)
	broken := errors.New("roto")
	source := fuentes.Fuente{Clase: fuentes.Cambio, Ref: "@1", Titulo: secret, Texto: secret, Autor: secret}
	for name, providers := range map[string][]fuentes.Proveedor{
		"falla el segundo":      {of("a", nil, source), of("b", broken)},
		"falla trayendo cosas":  {of("a", broken, source)},
		"tras uno a medias":     {of("a", fuentes.ErrParcial, source), of("b", broken)},
		"fallan los intentados": {fuentes.DeIntentos(attempts{[]fuentes.Intento{{Ref: "@1", Motivo: secret}}, broken})},
	} {
		res, err := fuentes.Reunir(outsider, c, providers...)
		if !errors.Is(err, broken) {
			t.Errorf("%s: el fallo se tragó: %v", name, err)
		}
		if len(res.Fuentes) != 0 || leaks(fmt.Sprintf("%+v %v", res, err)) {
			t.Errorf("%s: salió texto con el fallo: %+v", name, res)
		}
	}
}

type verifier struct{ held []jigd.Held }

func (v verifier) VerifyFull(context.Context, string) (jigd.VerifyFull, error) {
	return jigd.VerifyFull{Held: v.held}, nil
}

func TestDeIntentosSegunQuienPregunta(t *testing.T) {
	pool := dbtest.Pool(t)
	tapado.Registrar(claves.Marcar)
	ctx := context.Background()
	q := store.New(pool)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	person := func(handle, orgSlug string) (authz.Actor, store.Organization) {
		t.Helper()
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		must(err)
		org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: orgSlug, Name: orgSlug})
		must(err)
		must(q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: "owner"}))
		return authz.Actor{ID: u.ID, Kind: "person", Handle: handle}, org
	}
	ana, acme := person("ana", "acme")
	eva, _ := person("eva", "otra")

	// El mismo historial en un proyecto privado y en uno público, con la clave en el título, el motivo y el nombre del agente.
	project := func(slug, visibility string) store.Project {
		t.Helper()
		p, err := q.CreateProject(ctx, store.CreateProjectParams{OrgID: acme.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: visibility})
		must(err)
		change := func(tx int64, kind string, of *int64, motive string) {
			t.Helper()
			must(q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: tx, Parent: tx - 1, Kind: kind, OfTx: of,
				Agent: secret, Motive: motive, Files: 1, LandedAt: pgtype.Timestamptz{Time: time.Now().Add(time.Duration(tx-60) * time.Minute), Valid: true}}))
			must(q.InsertPathTouches(ctx, store.InsertPathTouchesParams{ProjectID: p.ID, Tx: tx, Touches: []byte(`[{"path":"a.go","op":"modify","size":1}]`)}))
		}
		reverted := int64(10)
		change(10, "land", nil, "probar "+secret)
		change(11, "revert", &reverted, "rompía "+secret)
		change(17, "land", nil, "señalado "+secret)
		return p
	}
	private, public := project("cerrado", "private"), project("abierto", "public")

	source := intentos.Fuente{Q: q, Authz: authz.New(q), JD: verifier{[]jigd.Held{{Tx: 17, Agent: secret, Said: []string{"falla " + secret}}}}}
	ask := func(p store.Project, as authz.Actor, outside bool) fuentes.Respuesta {
		t.Helper()
		asking := tapado.ConFuera(ctx, func(context.Context, uuid.UUID) bool { return outside })
		c := fuentes.Consulta{Project: p, Org: acme.Slug, Slug: p.Slug, Viewer: as, Objetivo: fuentes.Objetivo{Path: "a.go"}}
		// Dos veces el mismo proveedor: no repite.
		return gather(t, asking, c, fuentes.DeIntentos(source), fuentes.DeIntentos(source))
	}

	// Primero lo que sí sale: sin esto, lo de abajo pasaría con la base vacía.
	mine := ask(private, ana, false)
	if len(mine.Fuentes) != 2 || len(mine.Parcial) != 0 || !strings.Contains(mine.Fuentes[0].Texto+mine.Fuentes[1].Texto, secret) {
		t.Fatalf("la dueña: %+v, parcial %v", mine.Fuentes, mine.Parcial)
	}
	disabled := ana
	disabled.Disabled = true
	for name, as := range map[string]authz.Actor{"sin cuenta": {}, "de otra organización": eva, "dueña desactivada": disabled} {
		res := ask(private, as, true)
		if len(res.Fuentes) != 0 || len(res.Parcial) != 0 {
			t.Errorf("%s no lee el proyecto: ni fuentes ni parcial, salió %+v %v", name, res.Fuentes, res.Parcial)
		}
	}

	theirs := ask(public, eva, true)
	if len(theirs.Fuentes) != 2 {
		t.Fatalf("en el público salen, tapadas: %+v", theirs.Fuentes)
	}
	for _, f := range theirs.Fuentes {
		for name, value := range fields(f) {
			if leaks(value) {
				t.Errorf("%s de %s salió con la clave: %q", name, f.Ref, value)
			}
		}
	}
}
