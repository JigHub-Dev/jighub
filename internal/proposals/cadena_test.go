package proposals_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/proposals"
	"jighub/internal/store"
)

func on(number int, title string, files ...proposals.FileInput) proposals.Input {
	return proposals.Input{Title: title, On: number, Files: files}
}

// La de arriba enseña solo lo suyo, aunque se suba con la carpeta entera, y nada entra antes que lo de debajo: ni «Unir» ni
// «Unir cuando pase».
func TestEncadenadaSoloLoSuyoYEnOrden(t *testing.T) {
	ctx, svc, p, fj, ana, carmen, pool := newEnv(t)
	setRole(t, store.New(pool), p, carmen, "maintainer")
	low, err := svc.Create(ctx, p, ana, readme("uno"))
	if err != nil {
		t.Fatal(err)
	}
	high, err := svc.Create(ctx, p, ana, on(low.Number, "Encima",
		text("README.md", "# app\nuno\n"), // como lo deja la de abajo: no es cambio suyo
		text("main.go", "package main\n\n// dos\n")))
	if err != nil {
		t.Fatal(err)
	}
	if high.Below != low.Number || high.BelowRev != 1 || high.Files != 1 || high.Added != 2 {
		t.Fatalf("solo lo suyo: %+v", high)
	}
	merge := func(number int) error {
		_, err := svc.Merge(ctx, p, "/equipo/app", carmen, number, revOf(ctx, svc, p, number))
		return err
	}
	before := len(fj.lands)
	if err := merge(high.Number); !proposals.IsUserError(err) || !strings.Contains(err.Error(), fmt.Sprintf("primero tiene que entrar #%d", low.Number)) {
		t.Fatalf("fuera de orden: %v", err)
	}
	if why := svc.AutoMergeBlocked(ctx, p, high); !strings.Contains(why, "primero tiene que entrar") {
		t.Fatalf("unir cuando pase: %q", why)
	}
	if _, err := svc.RequestAutoMerge(ctx, p, carmen, high.Number, proposals.AutoMergeRequest{Version: 1}); err == nil {
		t.Fatal("unir cuando pase fuera de orden")
	}
	if len(fj.lands) != before {
		t.Fatalf("llegó a jig: %+v", fj.lands[before:])
	}
	c, err := svc.Chain(ctx, p, high)
	if err != nil || !c.Waiting || len(c.Below) != 1 || c.Below[0].Number != low.Number {
		t.Fatalf("cadena: %+v %v", c, err)
	}
	if c, err = svc.Chain(ctx, p, low); err != nil || len(c.Above) != 1 || c.Above[0].Number != high.Number {
		t.Fatalf("cadena desde abajo: %+v %v", c, err)
	}
	if err := merge(low.Number); err != nil {
		t.Fatal(err)
	}
	if err := merge(high.Number); err != nil {
		t.Fatalf("con la de abajo dentro: %v", err)
	}
}

// Cerrada la de abajo, la de encima lo dice y no entra.
func TestEncadenadaDeUnaCerradaNoEntra(t *testing.T) {
	ctx, svc, p, _, ana, carmen, pool := newEnv(t)
	setRole(t, store.New(pool), p, carmen, "maintainer")
	low, _ := svc.Create(ctx, p, ana, readme("uno"))
	high, err := svc.Create(ctx, p, ana, on(low.Number, "Encima", text("main.go", "package main\n// dos\n")))
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Close(ctx, p, carmen, low.Number, proposals.ReasonManual, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Merge(ctx, p, "/equipo/app", carmen, high.Number, 1); !proposals.IsUserError(err) || !strings.Contains(err.Error(), "se cerró sin entrar") {
		t.Fatalf("Merge: %v", err)
	}
	now, _ := svc.Get(ctx, p, high.Number)
	if c, err := svc.Chain(ctx, p, now); err != nil || !strings.Contains(c.Status, "se cerró sin entrar") {
		t.Fatalf("estado: %+v %v", c, err)
	}
}

// No se abre sobre lo que no se puede leer (se contesta como si no existiera), ni sobre una cerrada, ni más allá del máximo.
func TestEncadenadaQueNoSeAbre(t *testing.T) {
	ctx, svc, p, _, ana, carmen, pool := newEnv(t)
	q := store.New(pool)
	setRole(t, q, p, carmen, "maintainer")
	secret, err := q.EnsureProject(context.Background(), store.EnsureProjectParams{OrgID: p.OrgID, Slug: "cerrado", Name: "cerrado", JigdProject: "cerrado", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	in := on(1, "Encima", text("main.go", "package main\n// x\n"))
	if _, err := svc.Create(ctx, secret, ana, in); !proposals.IsUserError(err) || err.Error() != "No hay ninguna propuesta #1 en este proyecto." {
		t.Fatalf("sin poder leer: %v", err)
	}
	last, err := svc.Create(ctx, p, ana, readme("uno"))
	if err != nil {
		t.Fatal(err)
	}
	for i := 2; i <= proposals.MaxChain; i++ {
		last, err = svc.Create(ctx, p, ana, on(last.Number, fmt.Sprintf("Paso %d", i), text(fmt.Sprintf("p%d.txt", i), "x\n")))
		if err != nil {
			t.Fatalf("paso %d: %v", i, err)
		}
	}
	if _, err := svc.Create(ctx, p, ana, on(last.Number, "De más", text("de-mas.txt", "x\n"))); !proposals.IsUserError(err) || !strings.Contains(err.Error(), "Una cadena admite") {
		t.Fatalf("de más: %v", err)
	}
	if err := svc.Close(ctx, p, carmen, last.Number, proposals.ReasonManual, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Create(ctx, p, ana, on(last.Number, "Sobre cerrada", text("y.txt", "y\n"))); !proposals.IsUserError(err) || !strings.Contains(err.Error(), "cerrada") {
		t.Fatalf("sobre cerrada: %v", err)
	}
}

// colaCadenas hace de River: recoge lo que se encola en la transacción y lo trabaja después, nada dentro de la unión.
type colaCadenas struct{ pending []int }

func conColaCadenas(svc *proposals.Service) *colaCadenas {
	c := &colaCadenas{}
	svc.SetRestackQueue(func(_ context.Context, _ pgx.Tx, _ uuid.UUID, number int) error {
		c.pending = append(c.pending, number)
		return nil
	})
	return c
}

func (c *colaCadenas) drain(t *testing.T, ctx context.Context, svc *proposals.Service, p store.Project) {
	t.Helper()
	for len(c.pending) > 0 {
		n := c.pending[0]
		c.pending = c.pending[1:]
		if err := svc.RestackChain(ctx, p, n, false); err != nil {
			t.Fatal(err)
		}
	}
}

func chainOfNumber(t *testing.T, ctx context.Context, svc *proposals.Service, p store.Project, number int) (proposals.Proposal, proposals.Chain) {
	t.Helper()
	pr, err := svc.Get(ctx, p, number)
	if err != nil {
		t.Fatal(err)
	}
	c, err := svc.Chain(ctx, p, pr)
	if err != nil {
		t.Fatal(err)
	}
	return pr, c
}

// Al entrar la de abajo se encola la puesta al día, que no depende de este proceso: la de encima queda al día y sigue enseñando
// solo lo suyo; si choca no se toca y se dice. Repetir el trabajo no sube nada más.
func TestEncadenadaSePoneAlDiaSola(t *testing.T) {
	ctx, svc, p, fj, ana, carmen, pool := newEnv(t)
	svc.SetTrunkSyncInline(true)
	queue := conColaCadenas(svc)
	setRole(t, store.New(pool), p, carmen, "maintainer")
	low, _ := svc.Create(ctx, p, ana, readme("uno"))
	clean, err := svc.Create(ctx, p, ana, on(low.Number, "Limpia", text("main.go", "package main\n// dos\n")))
	if err != nil {
		t.Fatal(err)
	}
	broken, err := svc.Create(ctx, p, ana, on(low.Number, "Choca", text("lib/util.go", "package lib\n// tres\n")))
	if err != nil {
		t.Fatal(err)
	}
	fj.seed("app", map[string]string{"README.md": "# app\n", "main.go": "package main\n", "lib/util.go": "otra cosa\n"})
	if _, err := svc.Merge(ctx, p, "/equipo/app", carmen, low.Number, 1); err != nil {
		t.Fatal(err)
	}
	if len(queue.pending) != 1 || queue.pending[0] != low.Number {
		t.Fatalf("encolado: %v", queue.pending)
	}
	if now, c := chainOfNumber(t, ctx, svc, p, clean.Number); now.Rev != 1 || !c.Updating || !strings.Contains(c.Status, "poniéndose al día") {
		t.Fatalf("antes del trabajo: %+v %+v", now, c)
	}
	queue.drain(t, ctx, svc, p)
	now, c := chainOfNumber(t, ctx, svc, p, clean.Number)
	if now.Rev != 2 || now.Files != 1 || now.BaseTx <= clean.BaseTx || c.Updating || c.Failed != "" {
		t.Fatalf("no se puso al día: %+v %+v", now, c)
	}
	stuck, c := chainOfNumber(t, ctx, svc, p, broken.Number)
	if stuck.Rev != 1 || c.Updating || c.Failed == "" || !strings.Contains(c.Status, "No se pudo poner esta al día") {
		t.Fatalf("con choque no se toca y se dice: %+v %+v", stuck, c)
	}
	if err := svc.RestackChain(ctx, p, low.Number, false); err != nil {
		t.Fatal(err)
	}
	if again, _ := chainOfNumber(t, ctx, svc, p, clean.Number); again.Rev != 2 {
		t.Fatalf("repetir no sube otra: %+v", again)
	}
}

// Una versión nueva de la de abajo llega hasta lo más alto de la cadena.
func TestEncadenadaCambiaLaDeAbajoYLlegaArriba(t *testing.T) {
	ctx, svc, p, _, ana, _, _ := newEnv(t)
	svc.SetTrunkSyncInline(true)
	queue := conColaCadenas(svc)
	low, _ := svc.Create(ctx, p, ana, readme("uno"))
	mid, err := svc.Create(ctx, p, ana, on(low.Number, "Medio", text("README.md", "# app\nuno\ndos\n")))
	if err != nil {
		t.Fatal(err)
	}
	top, err := svc.Create(ctx, p, ana, on(mid.Number, "Arriba", text("README.md", "# app\nuno\ndos\ntres\n")))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AddRevision(ctx, p, ana, low.Number, proposals.Input{Files: []proposals.FileInput{text("README.md", "intro\n# app\nuno\n")}}); err != nil {
		t.Fatal(err)
	}
	queue.drain(t, ctx, svc, p)
	for _, want := range []struct{ number, below int }{{mid.Number, 2}, {top.Number, 2}} {
		now, c := chainOfNumber(t, ctx, svc, p, want.number)
		if now.Rev != 2 || now.BelowRev != want.below || now.Added != 1 || c.Updating || c.Failed != "" {
			t.Fatalf("#%d: %+v %+v", want.number, now, c)
		}
	}
}

// Si una de en medio no se puede poner al día, las de encima dicen cuál y por qué.
func TestEncadenadaAtascadaSeDiceArriba(t *testing.T) {
	ctx, svc, p, _, ana, _, _ := newEnv(t)
	svc.SetTrunkSyncInline(true)
	queue := conColaCadenas(svc)
	low, _ := svc.Create(ctx, p, ana, readme("uno"))
	mid, err := svc.Create(ctx, p, ana, on(low.Number, "Medio", text("README.md", "# app\nUNO\n")))
	if err != nil {
		t.Fatal(err)
	}
	top, err := svc.Create(ctx, p, ana, on(mid.Number, "Arriba", text("main.go", "package main\n// arriba\n")))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AddRevision(ctx, p, ana, low.Number, proposals.Input{Files: []proposals.FileInput{text("README.md", "# app\notra\n")}}); err != nil {
		t.Fatal(err)
	}
	queue.drain(t, ctx, svc, p)
	if _, c := chainOfNumber(t, ctx, svc, p, mid.Number); c.Failed == "" {
		t.Fatalf("medio: %+v", c)
	}
	if now, c := chainOfNumber(t, ctx, svc, p, top.Number); now.Rev != 1 || !strings.Contains(c.Status, fmt.Sprintf("#%d no se pudo poner al día", mid.Number)) {
		t.Fatalf("arriba: %+v %+v", now, c)
	}
}

// Lo que la frenaba puede arreglarse sin que cambie ella: se reintenta cuando toca, sin volver a avisar del mismo motivo, y
// tras el tope ya no.
func TestEncadenadaReintentaConEspera(t *testing.T) {
	ctx, svc, p, _, ana, carmen, pool := newEnv(t)
	svc.SetTrunkSyncInline(true)
	conColaCadenas(svc)
	setRole(t, store.New(pool), p, carmen, "maintainer")
	low, _ := svc.Create(ctx, p, ana, readme("uno"))
	high, err := svc.Create(ctx, p, ana, on(low.Number, "Encima", text("main.go", "package main\n// dos\n")))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Merge(ctx, p, "/equipo/app", carmen, low.Number, 1); err != nil {
		t.Fatal(err)
	}
	exec := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	count := func(sql string) (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, sql).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	run := func() {
		t.Helper()
		if err := svc.RestackChain(ctx, p, low.Number, false); err != nil {
			t.Fatal(err)
		}
	}
	const tries = "SELECT restack_tries FROM proposals WHERE below_number IS NOT NULL"
	const events = "SELECT count(*) FROM conv_events WHERE kind = 'proposal_restack_failed'"
	const due = "UPDATE proposals SET updated_at = now() - interval '1 hour', " +
		"restack_again_at = CASE WHEN below_number IS NOT NULL THEN now() - interval '1 second' END"
	exec("UPDATE users SET disabled_at = now() WHERE id = '" + ana.ID.String() + "'")
	run()
	run() // todavía no toca
	if n := count(tries); n != 1 || count(events) != 1 {
		t.Fatalf("primer fallo: %d intentos, %d avisos", n, count(events))
	}
	exec(due)
	if rows, err := svc.ChainsBehind(ctx); err != nil || len(rows) != 1 {
		t.Fatalf("barrido del reintento: %+v %v", rows, err)
	}
	run()
	if n := count(tries); n != 2 || count(events) != 1 {
		t.Fatalf("mismo motivo: %d intentos, %d avisos", n, count(events))
	}
	exec("UPDATE proposals SET restack_tries = 9, restack_again_at = now() - interval '1 second' WHERE below_number IS NOT NULL")
	run()
	if n := count("SELECT count(*) FROM proposals WHERE restack_again_at IS NOT NULL"); n != 0 {
		t.Fatalf("tras el tope no se reintenta: %d", n)
	}
	exec("UPDATE users SET disabled_at = NULL")
	exec("UPDATE proposals SET restack_again_at = now() - interval '1 second' WHERE below_number IS NOT NULL")
	run()
	if now, c := chainOfNumber(t, ctx, svc, p, high.Number); now.Rev != 2 || c.Failed != "" {
		t.Fatalf("devuelto el acceso: %+v %+v", now, c)
	}
}

// Si el trabajo se perdió, el barrido encuentra la que quedó atrás; hecha, ya no la encuentra.
func TestEncadenadaLaRecuperaElBarrido(t *testing.T) {
	ctx, svc, p, _, ana, carmen, pool := newEnv(t)
	svc.SetTrunkSyncInline(true)
	conColaCadenas(svc) // lo encolado no se trabaja
	setRole(t, store.New(pool), p, carmen, "maintainer")
	low, _ := svc.Create(ctx, p, ana, readme("uno"))
	if _, err := svc.Create(ctx, p, ana, on(low.Number, "Encima", text("main.go", "package main\n// dos\n"))); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Merge(ctx, p, "/equipo/app", carmen, low.Number, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE proposals SET updated_at = now() - interval '1 hour'"); err != nil {
		t.Fatal(err)
	}
	rows, err := svc.ChainsBehind(ctx)
	if err != nil || len(rows) != 1 || int(rows[0].Number) != low.Number {
		t.Fatalf("barrido: %+v %v", rows, err)
	}
	if err := svc.RestackChain(ctx, p, low.Number, false); err != nil {
		t.Fatal(err)
	}
	if rows, err = svc.ChainsBehind(ctx); err != nil || len(rows) != 0 {
		t.Fatalf("ya hecho: %+v %v", rows, err)
	}
}

// En una encadenada, la base de la comparación por celdas incluye lo de la de abajo.
func TestEncadenadaComparaPorCeldasSobreLaDeAbajo(t *testing.T) {
	ctx, svc, p, _, ana, _, _ := newEnv(t)
	low, err := svc.Create(ctx, p, ana, proposals.Input{Title: "Datos", Files: []proposals.FileInput{text("datos.csv", "a,b\n1,2\n")}})
	if err != nil {
		t.Fatal(err)
	}
	high, err := svc.Create(ctx, p, ana, on(low.Number, "Más datos", text("datos.csv", "a,b\n1,2\n3,4\n")))
	if err != nil {
		t.Fatal(err)
	}
	sides, found, err := svc.FileSides(ctx, p, high, "datos.csv", 1<<20)
	if err != nil || !found || sides.Why != "" || string(sides.Before) != "a,b\n1,2\n" {
		t.Fatalf("lados: %+v %v %v", sides, found, err)
	}
}

// La puesta al día no le da a nadie lo que no tenía: si quien la propuso ya no puede, no se sube nada, y sigue sin poder unirla.
func TestEncadenadaSinPermisoNoSePoneAlDia(t *testing.T) {
	ctx, svc, p, _, ana, carmen, pool := newEnv(t)
	svc.SetTrunkSyncInline(true)
	queue := conColaCadenas(svc)
	q := store.New(pool)
	setRole(t, q, p, carmen, "maintainer")
	bot, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "bot-ajeno", DisplayName: "Bot"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE users SET kind = 'agent', responsible_user_id = $2 WHERE id = $1", bot.ID, ana.ID); err != nil {
		t.Fatal(err)
	}
	bot.Kind, bot.ResponsibleUserID = "agent", &ana.ID
	low, _ := svc.Create(ctx, p, ana, readme("uno"))
	high, err := svc.Create(ctx, p, bot, on(low.Number, "Del agente", text("main.go", "package main\n// bot\n")))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Merge(ctx, p, "/equipo/app", bot, high.Number, 1); err == nil {
		t.Fatal("un agente sin permiso no une, ni fuera de orden ni después")
	}
	if _, err := pool.Exec(ctx, "UPDATE users SET disabled_at = now() WHERE id = $1", bot.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Merge(ctx, p, "/equipo/app", carmen, low.Number, 1); err != nil {
		t.Fatal(err)
	}
	queue.drain(t, ctx, svc, p)
	if now, c := chainOfNumber(t, ctx, svc, p, high.Number); now.Rev != 1 || !strings.Contains(c.Failed, "desactivada") {
		t.Fatalf("se subió a nombre de una cuenta desactivada: %+v %+v", now, c)
	}
}

// «Quitar de la cadena» solo con la de abajo cerrada: con ella abierta sería colarse.
func TestQuitarDeLaCadena(t *testing.T) {
	ctx, svc, p, _, ana, carmen, pool := newEnv(t)
	setRole(t, store.New(pool), p, carmen, "maintainer")
	low, _ := svc.Create(ctx, p, ana, readme("uno"))
	high, err := svc.Create(ctx, p, ana, on(low.Number, "Encima", text("main.go", "package main\n// dos\n")))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Unstack(ctx, p, ana, high.Number, 1); !proposals.IsUserError(err) || !strings.Contains(err.Error(), "no está cerrada") {
		t.Fatalf("con la de abajo abierta: %v", err)
	}
	if err := svc.Close(ctx, p, carmen, low.Number, proposals.ReasonManual, ""); err != nil {
		t.Fatal(err)
	}
	free, err := svc.Unstack(ctx, p, ana, high.Number, 1)
	if err != nil || free.Below != 0 || free.Rev != 2 || free.Files != 1 {
		t.Fatalf("quitada: %+v %v", free, err)
	}
	if _, err := svc.Merge(ctx, p, "/equipo/app", carmen, high.Number, 2); err != nil {
		t.Fatal(err)
	}
}
