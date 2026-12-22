package web_test

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"
)

// Una discusión oculta no publica su título ni su copia: al convertirla hace falta un título nuevo, y «Ocultar» alcanza la
// copia del issue igual que la resolución de un reporte.

func TestConvertirUnaDiscusionOcultaPideUnTituloNuevo(t *testing.T) {
	m := newModEnv(t)
	const convertir = "/equipo/jig/discusiones/1/convertir"
	expect(t, m.other.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"general"}, "titulo": {"titulo-oculto"}, "texto": {"secreto-oculto"}}), 303)
	expect(t, m.owner.cpost(t, "/equipo/jig/discusiones/1/estado", url.Values{"accion": {"ocultar"}}), 303)
	expect(t, m.owner.get(t, "/equipo/jig/discusiones/1"), 200, "Título nuevo para el issue")

	// Sin título, o con el oculto escrito de otra forma, no se abre nada.
	for _, form := range []url.Values{{}, {"titulo": {"  "}}, {"titulo": {" Titulo-Oculto "}}} {
		expect(t, m.owner.cpost(t, convertir, form), 303)
		if mustDisc(t, m.owner, 1).ConvertedIssue != nil {
			t.Fatalf("con %v no se convierte", form)
		}
	}
	// Quien la abrió, sin moderar, no la convierte ni con un título propio.
	m.other.cpost(t, convertir, url.Values{"titulo": {"Título de beto"}})
	if mustDisc(t, m.owner, 1).ConvertedIssue != nil {
		t.Fatal("solo quien modera convierte una discusión oculta")
	}

	expect(t, m.owner.cpost(t, convertir, url.Values{"titulo": {"Título nuevo"}}), 303)
	if mustDisc(t, m.owner, 1).ConvertedIssue == nil {
		t.Fatal("con un título nuevo se convierte")
	}
	b := expect(t, m.anonimo().get(t, "/equipo/jig/issues/1"), 200, "Título nuevo")
	if strings.Contains(b, "titulo-oculto") || strings.Contains(b, "secreto-oculto") {
		t.Error("el issue publica algo de la discusión oculta")
	}
}

func TestOcultarUnaDiscusionConvertidaOcultaSuCopia(t *testing.T) {
	m := newModEnv(t)
	anon := m.anonimo()
	const estado = "/equipo/jig/discusiones/1/estado"
	expect(t, m.other.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"general"}, "titulo": {"titulo-malo"}, "texto": {"secreto-apertura"}}), 303)
	expect(t, m.owner.cpost(t, "/equipo/jig/discusiones/1/convertir", url.Values{}), 303)
	expect(t, anon.get(t, "/equipo/jig/issues/1"), 200, "secreto-apertura")

	w := m.owner.cpost(t, estado, url.Values{"accion": {"ocultar"}})
	expect(t, w, 303)
	// El título se copió al issue y no se puede ocultar: se le dice a quien modera.
	expect(t, m.owner.getAfter(t, "/equipo/jig/discusiones/1", w), 200, "un título no se puede ocultar")
	if b := expect(t, anon.get(t, "/equipo/jig/issues/1"), 200, "Descripción oculta por moderación"); strings.Contains(b, "secreto-apertura") {
		t.Error("la copia del issue sigue a la vista")
	}
	var hiddenBy bool
	if err := m.pool(t).QueryRow(context.Background(), `SELECT hidden_by IS NOT NULL FROM discussions WHERE project_id = $1 AND number = 1`, m.proj.ID).Scan(&hiddenBy); err != nil || !hiddenBy {
		t.Errorf("queda anotado quién la ocultó: %v %v", hiddenBy, err)
	}

	// Volver a mostrar la discusión no restaura la copia: eso se hace desde el issue.
	w = m.owner.cpost(t, estado, url.Values{"accion": {"mostrar"}})
	expect(t, w, 303)
	expect(t, m.owner.getAfter(t, "/equipo/jig/discusiones/1", w), 200, "restáurala desde el issue")
	if b := expect(t, anon.get(t, "/equipo/jig/issues/1"), 200, "Descripción oculta por moderación"); strings.Contains(b, "secreto-apertura") {
		t.Error("mostrar la discusión devolvió la copia")
	}
}

func TestUnaDiscusionOcultaNoSeFija(t *testing.T) {
	m := newModEnv(t)
	const pagina, estado = "/equipo/jig/discusiones/1", "/equipo/jig/discusiones/1/estado"
	expect(t, m.other.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"general"}, "titulo": {"Una discusión"}, "texto": {"texto"}}), 303)
	expect(t, m.owner.get(t, pagina), 200, `value="fijar"`)
	expect(t, m.owner.cpost(t, estado, url.Values{"accion": {"ocultar"}}), 303)
	if b := expect(t, m.owner.get(t, pagina), 200, `value="mostrar"`); strings.Contains(b, `value="fijar"`) {
		t.Error("una discusión oculta ofrece «Fijar»")
	}

	// La petición puede llegar igual, desde una página abierta antes de ocultarla.
	w := m.owner.cpost(t, estado, url.Values{"accion": {"fijar"}})
	expect(t, w, 303)
	if b := expect(t, m.owner.getAfter(t, pagina, w), 200, "Una discusión oculta no se puede fijar."); strings.Contains(b, "Discusión fijada arriba") {
		t.Error("dice que la fijó")
	}
	if mustDisc(t, m.owner, 1).Pinned {
		t.Error("quedó fijada")
	}
}

// «Fijar» o «bloquear» leen la discusión antes de escribir: si la ocultan entretanto, sigue oculta.
func TestFijarOBloquearNoVuelveAMostrarLoOcultadoALaVez(t *testing.T) {
	m := newModEnv(t)
	ctx := context.Background()
	expect(t, m.other.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"general"}, "titulo": {"Una discusión"}, "texto": {"texto"}}), 303)
	for _, accion := range []string{"fijar", "bloquear"} {
		if _, err := m.pool(t).Exec(ctx, `UPDATE discussions SET hidden = false WHERE project_id = $1 AND number = 1`, m.proj.ID); err != nil {
			t.Fatal(err)
		}
		tx, err := m.pool(t).Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
		if _, err := tx.Exec(ctx, `SELECT 1 FROM discussions WHERE project_id = $1 AND number = 1 FOR UPDATE`, m.proj.ID); err != nil {
			t.Fatal(err)
		}
		code := make(chan int, 1)
		go func() {
			code <- m.owner.cpost(t, "/equipo/jig/discusiones/1/estado", url.Values{"accion": {accion}}).Code
		}()
		// La petición ya leyó la discusión a la vista y espera la fila para escribir.
		for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			var waiting int
			if err := m.pool(t).QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE $1::int = ANY(pg_blocking_pids(pid))`,
				int32(tx.Conn().PgConn().PID())).Scan(&waiting); err != nil {
				t.Fatal(err)
			}
			if waiting > 0 {
				break
			}
			if time.Now().After(end) {
				t.Fatalf("«%s» no llegó a escribir", accion)
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE discussions SET hidden = true, pinned = false WHERE project_id = $1 AND number = 1`, m.proj.ID); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if got := <-code; got != 303 {
			t.Fatalf("«%s»: %d", accion, got)
		}
		if !mustDisc(t, m.owner, 1).Hidden {
			t.Errorf("«%s» volvió a mostrar la discusión", accion)
		}
	}
	if d := mustDisc(t, m.owner, 1); !d.Locked {
		t.Error("el bloqueo no quedó escrito")
	}
}
