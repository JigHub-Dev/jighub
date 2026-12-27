package histlineas

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/store"
)

// contado cuenta lo que se le pide a jig. Solo, es el camino de antes: la lista y después archivo a archivo.
type contado struct {
	*jigd.Client
	juntas, listas, sueltos int
}

func (c *contado) DiffLight(ctx context.Context, project string, tx any, path string) (jigd.Diff, error) {
	c.juntas++
	return c.Client.DiffLight(ctx, project, tx, path)
}

func (c *contado) DiffStat(ctx context.Context, project string, tx uint64) (jigd.Diff, error) {
	c.listas++
	return c.Client.DiffStat(ctx, project, tx)
}

func (c *contado) DiffPath(ctx context.Context, project string, tx any, path string) (jigd.Diff, error) {
	c.sueltos++
	return c.Client.DiffPath(ctx, project, tx, path)
}

// historia es un proyecto de jig al que se le van entrando cambios.
type historia struct {
	t    *testing.T
	jd   *jigdtest.Server
	name string
	tip  uint64
}

func (h *historia) cambia(motive string, files map[string]string, gone ...string) {
	h.t.Helper()
	var list []map[string]any
	for path, body := range files {
		list = append(list, map[string]any{"path": path, "content": body})
	}
	for _, path := range gone {
		list = append(list, map[string]any{"path": path, "delete": true})
	}
	var out struct{ Tx uint64 }
	raw := h.jd.Call("land", map[string]any{"project": h.name, "motive": motive, "task": motive, "agent": "jigdtest", "files": list})
	if err := json.Unmarshal(raw, &out); err != nil || out.Tx == 0 {
		h.t.Fatalf("no entró %q: %s", motive, raw)
	}
	h.tip = out.Tx
}

// bloque son n líneas distintas, cada una con bastante que decir como para seguirla.
func bloque(tag string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("\tvalor_%s_%d := calculaElImporteDelPedido(pedidoNumero%d, descuento)", tag, i, i)
	}
	return out
}

func texto(parts ...[]string) string {
	var out []string
	for _, p := range parts {
		out = append(out, p...)
	}
	return strings.Join(out, "\n") + "\n"
}

// Pedir cada cambio de una vez da la misma autoría y guarda lo mismo que pedirlo archivo a archivo, también cuando jig recorta la
// respuesta o el cambio es demasiado grande para retenerlo (y entonces se pide como antes).
func TestPedirElCambioDeUnaVezDaLaMismaAutoria(t *testing.T) {
	jd := jigdtest.Start(t)
	pool := dbtest.Pool(t)
	q := store.New(pool)
	ctx := context.Background()
	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	const binary = "PNG\x00\x01\x02\x03 uno"

	cases := []struct {
		name, path string
		build      func(h *historia)
		sueltos    int // diffs de un archivo que aún se piden
	}{
		{name: "varios", path: "destino.go", sueltos: 0, build: func(h *historia) {
			d, u, s, r := bloque("d", 5), bloque("u", 10), bloque("s", 10), bloque("r", 10)
			h.jd.Create(h.name, map[string]string{"destino.go": texto(d), "uno.go": texto(u), "dos.go": texto(s), "tres.go": texto(r)})
			h.cambia("muda de uno", map[string]string{"destino.go": texto(d, u[2:7]), "uno.go": texto(u[:2], u[7:]),
				"dos.go": texto(s[:8], bloque("s2", 2)), "tres.go": texto(r[:8])})
			h.cambia("muda de dos", map[string]string{"destino.go": texto(d, u[2:7], s[:4]), "dos.go": texto(s[4:8], bloque("s2", 2)),
				"tres.go": texto(r[:6])})
		}},
		{name: "renombres", path: "final.go", sueltos: 0, build: func(h *historia) {
			o, p := bloque("o", 20), bloque("p", 24)
			h.jd.Create(h.name, map[string]string{"origen.go": texto(o), "otro.go": texto(p)})
			h.cambia("renombra y trae", map[string]string{"movido.go": texto(o[:14], p[3:7]), "otro.go": texto(p[:3], p[7:])}, "origen.go")
			h.cambia("renombra otra vez", map[string]string{"final.go": texto(o[:14], p[3:7], bloque("f", 2))}, "movido.go")
			h.cambia("trae de un renombrado", map[string]string{"final.go": texto(o[:14], p[3:7], bloque("f", 2), p[10:15]),
				"otro2.go": texto(p[:3], p[7:10], p[15:])}, "otro.go")
		}},
		{name: "reversion", path: "destino.go", sueltos: 1, build: func(h *historia) {
			d, a := bloque("d", 12), bloque("a", 12)
			h.jd.Create(h.name, map[string]string{"destino.go": texto(d), "aux.go": texto(a)})
			h.cambia("cambia", map[string]string{"destino.go": texto(d[:3], bloque("x", 3), d[6:]), "aux.go": texto(a[:11])})
			h.jd.Call("revert", map[string]any{"project": h.name, "tx": h.tip, "motive": "mejor no", "agent": "leo"})
			h.cambia("muda de aux", map[string]string{"destino.go": texto(d, a[2:7]), "aux.go": texto(a[:2], a[7:])})
		}},
		{name: "creado", path: "nuevo.go", sueltos: 0, build: func(h *historia) {
			a, b := bloque("a", 15), bloque("b", 5)
			h.jd.Create(h.name, map[string]string{"a.go": texto(a), "b.go": texto(b)})
			h.cambia("saca a un archivo", map[string]string{"a.go": texto(a[8:]), "nuevo.go": texto(a[:8], bloque("n", 2)),
				"b.go": texto(b[:4]), "c.go": texto(bloque("c", 4))})
		}},
		{name: "binario", path: "destino.go", sueltos: 0, build: func(h *historia) {
			a := bloque("a", 15)
			h.jd.Create(h.name, map[string]string{"a.go": texto(a), "img.bin": binary, "vieja.bin": binary + " otra"})
			h.cambia("con binarios", map[string]string{"destino.go": texto(a[3:9]), "a.go": texto(a[:3], a[9:]),
				"img.bin": binary + " dos"}, "vieja.bin")
		}},
		// aaa.go llena el tope de jig: destino.go y zzz.go llegan sin texto. El cambio de después viene entero.
		{name: "recortado", path: "destino.go", sueltos: 3, build: func(h *historia) {
			d, z := bloque("d", 3), bloque("z", 12)
			h.jd.Create(h.name, map[string]string{"aaa.go": texto(bloque("viejo", 1200)), "destino.go": texto(d), "zzz.go": texto(z)})
			h.cambia("reescribe y muda", map[string]string{"aaa.go": texto(bloque("nuevo", 1200)), "destino.go": texto(d, z[2:7]),
				"zzz.go": texto(z[:2], z[7:])})
			h.cambia("muda lo demás", map[string]string{"destino.go": texto(d, z[2:7], z[7:]), "zzz.go": texto(z[:2])})
		}},
		{name: "muchos archivos", path: "destino.go", sueltos: 2, build: func(h *historia) {
			d, z := bloque("d", 3), bloque("z", 12)
			before, after := map[string]string{"destino.go": texto(d), "aaa.go": texto(z)}, map[string]string{"destino.go": texto(d, z[2:9]), "aaa.go": texto(z[:2], z[9:])}
			for i := range 600 {
				tag := fmt.Sprintf("m%03d", i)
				before["m/"+tag+".go"], after["m/"+tag+".go"] = texto(bloque(tag, 3)), texto(bloque(tag, 2), bloque(tag+"b", 1))
			}
			h.jd.Create(h.name, before)
			h.cambia("cambia cientos", after)
		}},
		// Un solo archivo: jig lo manda entero aunque pase de su tope, pero pesa más de maxJoined y no se retiene.
		{name: "archivo gigante", path: "destino.go", sueltos: 1, build: func(h *historia) {
			old := bloque("g", 9000)
			h.jd.Create(h.name, map[string]string{"destino.go": texto(old)})
			// El tramo de 60 se queda como contexto: así el de 10 sale como puesto y hay que seguirlo.
			h.cambia("reescribe", map[string]string{"destino.go": texto(old[200:260], old[100:110], bloque("h", 9000))})
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := &historia{t: t, jd: jd, name: fmt.Sprintf("caso-%s", strings.ReplaceAll(c.name, " ", "-")), tip: 1}
			c.build(h)
			client := jigd.New(jd.Socket)
			br, err := client.Blame(ctx, h.name, c.path, h.tip)
			if err != nil {
				t.Fatal(err)
			}
			data, _, err := client.ReadFile(ctx, h.name, h.tip, c.path, 0)
			if err != nil {
				t.Fatal(err)
			}
			in := MoveInput{Path: c.path, Renamed: br.RenamedFrom, Lines: strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")}
			in.LineTx = make([]uint64, len(in.Lines))
			for _, r := range br.Ranges {
				for i := r.From; r.Tx != nil && i <= r.To; i++ {
					in.LineTx[i-1] = *r.Tx
				}
			}
			follow := func(src MoveSource, p store.Project) MoveResult {
				t.Helper()
				in := in
				in.Reverted = Reverted(q, client, p, in.LineTx, nil)
				res, err := FollowMoves(ctx, src, h.name, in)
				if err != nil || res.Cut {
					t.Fatal(err, res.Cut)
				}
				return res
			}
			project := func(slug string) store.Project {
				t.Helper()
				p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: slug, Name: slug, JigdProject: h.name, Visibility: "private"})
				if err != nil {
					t.Fatal(err)
				}
				return p
			}
			before, after := project(h.name+"-antes"), project(h.name+"-ahora")

			old, now := &contado{Client: client}, &contado{Client: client}
			want := follow(old, before)
			got := follow(&joined{wholeSource: now}, after)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("la autoría cambia:\nantes %v %+v\nahora %v %+v", want.LineTx, want.From, got.LineTx, got.From)
			}
			if !want.Any() {
				t.Fatal("ninguna línea venía de otro sitio: el caso no compara nada")
			}
			if now.listas != 0 || now.juntas != old.listas || now.sueltos != c.sueltos || old.sueltos < max(c.sueltos, 1) {
				t.Errorf("antes: %d listas y %d sueltos; ahora: %d juntas, %d listas y %d sueltos (quería %d)",
					old.listas, old.sueltos, now.juntas, now.listas, now.sueltos, c.sueltos)
			}

			// Con la base: la misma autoría, las mismas filas guardadas y, la segunda vez, nada que pedir a jig.
			old, now = &contado{Client: client}, &contado{Client: client}
			for _, run := range []struct {
				p   store.Project
				src MoveSource
			}{{before, old}, {after, &joined{wholeSource: now}}, {after, &joined{wholeSource: now}}} {
				asked := now.juntas + now.sueltos
				if got := follow(saved{MoveSource: run.src, db: q, project: run.p.ID, scope: "x"}, run.p); !reflect.DeepEqual(got, want) {
					t.Fatalf("con la base cambia: %v, quería %v", got.LineTx, want.LineTx)
				}
				if asked > 0 && now.juntas+now.sueltos != asked && c.name != "archivo gigante" {
					t.Errorf("lo guardado se volvió a pedir: %d más", now.juntas+now.sueltos-asked)
				}
			}
			rows := func(p store.Project) (out string) {
				t.Helper()
				if err := pool.QueryRow(ctx, `SELECT string_agg(tx || ' ' || path || ' ' || encode(data, 'hex'), E'\n' ORDER BY tx, path)
					FROM move_diff_cache WHERE project_id = $1`, p.ID).Scan(&out); err != nil {
					t.Fatal(err)
				}
				return out
			}
			if rows(after) != rows(before) {
				t.Error("lo guardado no es lo mismo que antes")
			}
		})
	}
}
