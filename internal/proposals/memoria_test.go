package proposals_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// sinMemoria llena la parte de las peticiones de tope.Heavy hasta que acabe la prueba.
func sinMemoria(t *testing.T) {
	t.Helper()
	for range 3 {
		who := uuid.New()
		ctx := authz.WithActor(context.Background(), func() authz.Actor { return authz.Actor{ID: who} })
		_, release, err := tope.Heavy.Reserve(ctx, tope.Heavy.Total()/4)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(release)
	}
}

// Sin memoria, nada de lo que carga una versión entera llega a cargarla; listar los archivos y traer un diff sigue saliendo.
func TestSinMemoriaNoSeCargaLaPropuesta(t *testing.T) {
	ctx, svc, p, fj, ana, carmen, pool := newEnv(t)
	setRole(t, store.New(pool), p, carmen, "maintainer") // unir pide poder hacer land
	pr, err := svc.Create(ctx, p, ana, readme("uno"))
	if err != nil {
		t.Fatal(err)
	}
	who := authz.WithActor(ctx, func() authz.Actor { return authz.Actor{ID: carmen.ID} })
	sinMemoria(t)
	read := fj.reads.Load()
	for name, do := range map[string]func() error{
		"comprobar": func() error { _, err := svc.Checks(who, p, pr); return err },
		"precargar": func() error { _, _, err := svc.ContentsOnTip(who, p, pr); return err },
		"ver":       func() error { _, _, err := svc.ReserveView(who, pr); return err },
		"unir":      func() error { _, err := svc.Merge(who, p, "/x", carmen, pr.Number, pr.Rev); return err },
		"al día":    func() error { _, err := svc.Rebase(who, p, carmen, pr.Number, pr.Rev); return err },
		"sugerencia": func() error {
			_, err := svc.ApplySuggestion(who, p, carmen, pr.Number, pr.Rev, proposals.Suggestion{Path: "README.md", At: 1, Line: 1})
			return err
		},
	} {
		var busy *tope.MemoryError
		if err := do(); !errors.As(err, &busy) {
			t.Errorf("%s: quiero la negativa de memoria, sale %v", name, err)
		}
	}
	if n := fj.reads.Load(); n != read {
		t.Errorf("sin memoria no se lee nada de jig: %d lecturas", n-read)
	}
	files, err := svc.Files(who, pr, 0)
	if err != nil || len(files) != 1 || files[0].Diff != "" || files[0].NotCompared() {
		t.Fatalf("lista sin contenidos: %+v %v", files, err)
	}
	if diff, found, err := svc.FileDiff(who, p, pr, "README.md"); err != nil || !found || diff == "" {
		t.Fatalf("diff de un archivo: %q %v %v", diff, found, err)
	}
}

// Mientras jig entra la propuesta no queda apartado lo de armarla: solo lo que sigue cargado.
func TestUnirNoRetieneLaMemoriaMientrasEsperaAJig(t *testing.T) {
	ctx, svc, p, fj, ana, carmen, pool := newEnv(t)
	setRole(t, store.New(pool), p, carmen, "maintainer") // unir pide poder hacer land
	pr, err := svc.Create(ctx, p, ana, readme("uno"))
	if err != nil {
		t.Fatal(err)
	}
	who := authz.WithActor(ctx, func() authz.Actor { return authz.Actor{ID: carmen.ID} })
	svc.Wait() // la subida al tronco que deja Create aparta lo suyo: aquí se mide solo lo que aparta unir
	before, during := tope.Heavy.Used(), int64(-1)
	fj.beforeLand = func() { during = tope.Heavy.Used() - before }
	if _, err := svc.Merge(who, p, "/x", carmen, pr.Number, pr.Rev); err != nil {
		t.Fatal(err)
	}
	if during < 0 || during >= 32<<20 {
		t.Fatalf("apartado mientras jig entraba: %d", during)
	}
	if left := tope.Heavy.Used() - before; left != 0 {
		t.Fatalf("al acabar no queda nada: %d", left)
	}
}

// cedido espera, dentro de una lectura de jig que tarda, a que lo apartado desde before baje de lo de actuar sobre una versión
// (32 MiB como poco).
func cedido(t *testing.T, before int64) {
	t.Helper()
	for limit := time.Now().Add(5 * time.Second); tope.Heavy.Used()-before >= 32<<20; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(limit) {
			t.Errorf("jig tarda y sigue apartado %d", tope.Heavy.Used()-before)
			return
		}
	}
}

// Mientras se prepara la unión, una lectura lenta a jig no retiene lo de armarla; al contestar se recupera y la unión sigue.
func TestPrepararUnirNoRetieneLaMemoriaSiJigTarda(t *testing.T) {
	ctx, svc, p, fj, ana, carmen, pool := newEnv(t)
	setRole(t, store.New(pool), p, carmen, "maintainer") // unir pide poder hacer land
	pr, err := svc.Create(ctx, p, ana, readme("uno"))
	if err != nil {
		t.Fatal(err)
	}
	who := authz.WithActor(ctx, func() authz.Actor { return authz.Actor{ID: carmen.ID} })
	svc.Wait()
	before, slow := tope.Heavy.Used(), false
	fj.beforeRead = func() {
		slow = true
		cedido(t, before)
	}
	if _, err := svc.Merge(who, p, "/x", carmen, pr.Number, pr.Rev); err != nil {
		t.Fatal(err)
	}
	if !slow {
		t.Fatal("unir no leyó ningún archivo de jig")
	}
	if left := tope.Heavy.Used() - before; left != 0 {
		t.Fatalf("al acabar no queda nada: %d", left)
	}
}

// Si mientras jig tardaba otro tomó el turno del trabajo grande, se responde «ocupado», no se pide la unión, la propuesta sigue
// abierta y se puede unir después.
func TestPrepararUnirSinSitioAlVolverDeJig(t *testing.T) {
	ctx, svc, p, fj, ana, carmen, pool := newEnv(t)
	setRole(t, store.New(pool), p, carmen, "maintainer") // unir pide poder hacer land
	pr, err := svc.Create(ctx, p, ana, readme("uno"))
	if err != nil {
		t.Fatal(err)
	}
	who := authz.WithActor(ctx, func() authz.Actor { return authz.Actor{ID: carmen.ID} })
	svc.Wait()
	// Con 96 MiB, actuar sobre una versión (más de 32) es un trabajo grande.
	total := tope.Heavy.Total()
	tope.Heavy.SetTotal(96 << 20)
	t.Cleanup(func() { tope.Heavy.SetTotal(total) })
	before, lands := tope.Heavy.Used(), len(fj.lands)
	release := func() {}
	t.Cleanup(func() { release() })
	fj.beforeRead = func() {
		cedido(t, before)
		id := uuid.New()
		other := authz.WithActor(context.Background(), func() authz.Actor { return authz.Actor{ID: id} })
		// 33 MiB: otro trabajo grande, que deja libre lo que la unión tiene que recuperar. Solo falta el turno.
		_, free, err := tope.Heavy.TryReserve(other, 33<<20)
		if err != nil {
			t.Errorf("mientras jig tarda entra otro trabajo grande: %v", err)
			return
		}
		release = free
	}
	_, err = svc.Merge(who, p, "/x", carmen, pr.Number, pr.Rev)
	var busy *tope.MemoryError
	if !errors.As(err, &busy) || busy.TooBig {
		t.Fatalf("quiero «ocupado», sale %v", err)
	}
	if len(fj.lands) != lands {
		t.Fatal("sin sitio no se entra nada en jig")
	}
	if got, err := svc.Get(ctx, p, pr.Number); err != nil || got.State != proposals.StateOpen {
		t.Fatalf("la propuesta sigue abierta: %+v %v", got, err)
	}
	release()
	if left := tope.Heavy.Used() - before; left != 0 {
		t.Fatalf("al acabar no queda nada: %d", left)
	}
	if _, err := svc.Merge(who, p, "/x", carmen, pr.Number, pr.Rev); err != nil {
		t.Fatalf("con el turno libre se une: %v", err)
	}
	if got, err := svc.Get(ctx, p, pr.Number); err != nil || got.State != proposals.StateMerged {
		t.Fatalf("unida: %+v %v", got, err)
	}
	svc.Wait()
}

// Una propuesta para la que no hay sitio no deja sin recalcular las comprobaciones de las demás.
func TestRefreshChecksSkipsTheOneWithoutRoom(t *testing.T) {
	ctx, svc, p, _, _, carmen, _ := newEnv(t)
	var numbers []int
	// La grande va en medio: en cualquier orden queda alguna detrás de ella.
	for _, f := range []proposals.FileInput{
		{Path: "a.md", Content: []byte("a\n")},
		{Path: "grande.txt", Content: []byte(strings.Repeat(strings.Repeat("x", 99)+"\n", 6000))},
		{Path: "b.md", Content: []byte("b\n")},
	} {
		pr, err := svc.Create(ctx, p, carmen, proposals.Input{Title: f.Path, Files: []proposals.FileInput{f}})
		if err != nil {
			t.Fatal(err)
		}
		numbers = append(numbers, pr.Number)
	}
	who := authz.WithActor(ctx, func() authz.Actor { return authz.Actor{ID: carmen.ID} })
	svc.Wait()
	// Con 12 MiB la grande no cabe (rechazo inmediato) y las otras dos sí.
	total := tope.Heavy.Total()
	tope.Heavy.SetTotal(12 << 20)
	t.Cleanup(func() { tope.Heavy.SetTotal(total) })
	changed, err := svc.RefreshChecks(who, p)
	if err != nil {
		t.Fatalf("una sin sitio no corta las demás: %v", err)
	}
	slices.Sort(changed)
	if want := []int{numbers[0], numbers[2]}; !slices.Equal(changed, want) {
		t.Fatalf("recalculadas %v, quiero %v", changed, want)
	}
}
