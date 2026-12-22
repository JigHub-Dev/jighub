package proposals_test

import (
	"strings"
	"testing"
	"time"

	"jighub/internal/authz"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// Ataque: quien mantiene, poniendo al día o aplicando sugerencias, no carga a su cuenta lo de un extraño; y lo propuesto lo puede
// borrar quien lo paga, y solo él.
func TestAtaquePagadorOriginalYBorrarLoPropio(t *testing.T) {
	ctx, svc, p, fj, ana, carmen, pool := newEnv(t)
	pr, err := svc.Create(ctx, p, ana, readme("extra"))
	if err != nil {
		t.Fatal(err)
	}
	fj.seed("app", map[string]string{"README.md": "# app\n", "main.go": "package main // otro\n", "lib/util.go": "package lib\n"})
	if pr, err = svc.Rebase(ctx, p, carmen, pr.Number, pr.Rev); err != nil || pr.Rev != 2 {
		t.Fatalf("poner al día: %+v %v", pr, err)
	}
	if _, err := svc.Rebase(ctx, p, carmen, pr.Number, pr.Rev); !proposals.IsUserError(err) {
		t.Fatalf("ya al día no se amontona otra versión: %v", err)
	}
	if _, err := svc.ApplySuggestion(ctx, p, carmen, pr.Number, pr.Rev, proposals.Suggestion{Path: "README.md", At: 2, Line: 2, Original: "extra", Lines: []string{"mejor"}, By: "carmen"}); err != nil {
		t.Fatal(err)
	}
	var suyas, total int
	if err := pool.QueryRow(ctx, "SELECT count(*) FILTER (WHERE charged_user = $1), count(*) FROM proposal_revisions", ana.ID).Scan(&suyas, &total); err != nil {
		t.Fatal(err)
	}
	if total != 3 || suyas != 3 {
		t.Fatalf("lo vuelto a guardar lo paga quien lo propuso: %d de %d", suyas, total)
	}
	if rows, err := svc.Charged(ctx, &carmen.ID, nil); err != nil || len(rows) != 0 {
		t.Fatalf("carmen no paga nada: %+v %v", rows, err)
	}
	if err := svc.Purge(ctx, carmen, pr.ID); err != proposals.ErrNotFound {
		t.Fatalf("quien no paga no borra: %v", err)
	}
	if err := svc.Purge(ctx, ana, pr.ID); err != nil {
		t.Fatal(err)
	}
	if rows, err := svc.Charged(ctx, &ana.ID, nil); err != nil || len(rows) != 0 {
		t.Fatalf("lo borrado sigue contando: %+v %v", rows, err)
	}
	now, err := svc.Get(ctx, p, pr.Number)
	if err != nil || now.State != proposals.StateClosed {
		t.Fatalf("abierta se retira: %+v %v", now, err)
	}
	if err := svc.Reopen(ctx, p, authz.ActorOf(ana), pr.Number); !proposals.IsUserError(err) {
		t.Fatalf("vacía no se reabre: %v", err)
	}
}

// Ataque: la autora borra el contenido justo mientras otra persona une. No se borra nada: el código está entrando en el tronco.
func TestAtaqueBorrarMientrasSeUne(t *testing.T) {
	ctx, svc, p, fj, ana, carmen, pool := newEnv(t)
	setRole(t, store.New(pool), p, carmen, "maintainer") // unir pide poder hacer land
	pr, err := svc.Create(ctx, p, ana, readme("extra"))
	if err != nil {
		t.Fatal(err)
	}
	svc.Wait() // que el gancho lo dispare la unión y no la subida de fondo
	purged, closed := make(chan error, 1), make(chan error, 1)
	fj.beforeLand = func() {
		go func() { purged <- svc.Purge(ctx, ana, pr.ID) }()
		go func() { closed <- svc.Close(ctx, p, ana, pr.Number, proposals.ReasonAuthor, "") }()
		time.Sleep(500 * time.Millisecond) // lo que tarda el land: las dos tienen que estar esperando
		select {
		case err := <-purged:
			t.Errorf("borró o falló sin esperar a la unión: %v", err)
			purged <- err
		case err := <-closed:
			t.Errorf("cerró sin esperar a la unión: %v", err)
			closed <- err
		default:
		}
	}
	if _, err := svc.Merge(ctx, p, "/equipo/app", carmen, pr.Number, pr.Rev); err != nil {
		t.Fatal(err)
	}
	for name, ch := range map[string]chan error{"borrar": purged, "cerrar": closed} {
		if err := <-ch; !proposals.IsUserError(err) {
			t.Fatalf("%s una propuesta que se acaba de unir: %v", name, err)
		}
	}
	now, err := svc.Get(ctx, p, pr.Number)
	if err != nil || now.State != proposals.StateMerged {
		t.Fatalf("queda unida: %+v %v", now, err)
	}
	var files int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM proposal_changes").Scan(&files); err != nil || files != 1 {
		t.Fatalf("su contenido sigue entero: %d %v", files, err)
	}
}

// Ataque: guardar otra vez lo mismo no se cobra dos veces, y a quien subió una versión ajena no se le carga lo que pide la autora.
func TestAtaqueVolverAGuardarNoCobraDosVeces(t *testing.T) {
	ctx, svc, p, _, ana, carmen, _ := newEnv(t)
	in := readme("extra")
	in.Files = append(in.Files, proposals.FileInput{Path: "grande.txt", Content: []byte(strings.Repeat("x\n", 20000))})
	pr, err := svc.Create(ctx, p, ana, in)
	if err != nil {
		t.Fatal(err)
	}
	charged := func(u store.User) (n int64) {
		rows, err := svc.Charged(ctx, &u.ID, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			n += r.Bytes
		}
		return n
	}
	apply := func(line string) {
		t.Helper()
		sg := proposals.Suggestion{Path: "README.md", At: uint64(pr.Rev), Line: 2, Original: "extra", Lines: []string{line}, By: "carmen"}
		if pr, err = svc.ApplySuggestion(ctx, p, ana, pr.Number, pr.Rev, sg); err != nil {
			t.Fatal(err)
		}
	}
	first := charged(ana)
	apply("mejor")
	if grew := charged(ana) - first; grew <= 0 || grew > 2000 {
		t.Fatalf("la sugerencia cobra solo lo que cambia: %d sobre %d", grew, first)
	}
	if pr, err = svc.AddRevision(ctx, p, carmen, pr.Number, in); err != nil {
		t.Fatal(err)
	}
	theirs, mine := charged(carmen), charged(ana)
	apply("otra")
	if got := charged(carmen); got != theirs {
		t.Fatalf("a quien subió no se le carga más: %d y eran %d", got, theirs)
	}
	if charged(ana) <= mine {
		t.Fatalf("lo nuevo lo paga la autora: %d y eran %d", charged(ana), mine)
	}
}

// Ataque: disco gratis a base de volver a guardar. Lo guardado sin cobrar nunca pasa de lo cobrado.
func TestAtaqueCopiasSinCobrarTienenTope(t *testing.T) {
	ctx, svc, p, _, ana, _, pool := newEnv(t)
	in := readme("extra")
	in.Files = append(in.Files, proposals.FileInput{Path: "grande.txt", Content: []byte(strings.Repeat("x\n", 20000))})
	pr, err := svc.Create(ctx, p, ana, in)
	if err != nil {
		t.Fatal(err)
	}
	line := "extra"
	for _, next := range []string{"a", "b", "c", "d", "e", "f"} {
		sg := proposals.Suggestion{Path: "README.md", At: uint64(pr.Rev), Line: 2, Original: line, Lines: []string{next}, By: "carmen"}
		if pr, err = svc.ApplySuggestion(ctx, p, ana, pr.Number, pr.Rev, sg); err != nil {
			t.Fatal(err)
		}
		line = next
	}
	var paid, free int64
	const size = "octet_length(path) + COALESCE(octet_length(old_path), 0) + COALESCE(octet_length(new_content), 0) + octet_length(diff)"
	if err := pool.QueryRow(ctx, "SELECT COALESCE(sum("+size+") FILTER (WHERE NOT reused), 0), COALESCE(sum("+size+") FILTER (WHERE reused), 0) FROM proposal_changes").Scan(&paid, &free); err != nil {
		t.Fatal(err)
	}
	if free == 0 || free > paid {
		t.Fatalf("sin cobrar %d, cobrado %d", free, paid)
	}
}
