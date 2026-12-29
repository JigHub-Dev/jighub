package salud

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"jighub/internal/dbtest"
	"jighub/internal/jobs"
	"jighub/internal/notify"
	"jighub/internal/store"
)

type buzon struct {
	subjects, bodies []string
	err              error
}

func (b *buzon) Deliver(_ context.Context, _ notify.Class, _, subject, body string) error {
	if b.err != nil {
		return b.err
	}
	b.subjects, b.bodies = append(b.subjects, subject), append(b.bodies, body)
	return nil
}

func nuevaVigia(t *testing.T) (*Vigia, *buzon, *time.Time) {
	t.Helper()
	ctx := context.Background()
	pool := dbtest.Pool(t)
	q := store.New(pool)
	if _, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET is_instance_admin = true, email = 'ana@ejemplo.test' WHERE handle = 'ana'`); err != nil {
		t.Fatal(err)
	}
	// Dar la administración encola un corte en jigd (disparador de users). En jighub lo hace al momento la cola de cortes, que
	// está siempre; aquí no corre ninguna y, al adelantar el reloj, contaría como atascado. Solo ese y solo en esa cola.
	if _, err := pool.Exec(ctx, `DELETE FROM river_job WHERE kind = $1 AND queue = $2`, jobs.RevokeJigdArgs{}.Kind(), jobs.QueueRevoke); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	mail := &buzon{}
	v := &Vigia{Pool: pool, Q: q, Mail: mail, BaseURL: "https://hub.test"}
	v.Now = func() time.Time { return now }
	return v, mail, &now
}

func revisar(t *testing.T, v *Vigia, mail *buzon, now *time.Time, after time.Duration, want int) {
	t.Helper()
	*now = now.Add(after)
	if err := v.Revisar(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(mail.subjects) != want {
		t.Fatalf("salieron %d correos, quería %d: %q", len(mail.subjects), want, mail.subjects)
	}
}

func TestAvisosDeRespaldoDiscoYTrabajos(t *testing.T) {
	ctx := context.Background()
	v, mail, now := nuevaVigia(t)
	state := Respaldo{Known: true}
	v.Respaldos = func(time.Time) Respaldo { return state }
	check := func(after time.Duration, want int) {
		t.Helper()
		revisar(t, v, mail, now, after, want)
	}
	check(0, 0)            // recién instalada, sin respaldo todavía
	check(27*time.Hour, 1) // sigue sin ninguno
	state.Last, state.Late = now.Add(-48*time.Hour), true
	check(48*time.Hour, 1) // sigue igual
	check(6*24*time.Hour, 2)
	state.Late = false
	check(time.Minute, 3) // ya está
	if !strings.Contains(mail.subjects[2], "vuelve a estar bien") {
		t.Fatalf("asunto: %q", mail.subjects[2])
	}
	state.Late = true
	check(time.Hour, 3) // volvió antes de un día
	check(24*time.Hour, 4)

	state.Late = false
	v.Disco = func() (int, error) { return diskFullAt, nil }
	mail.err = errors.New("el servidor de correo no contesta")
	if err := v.Revisar(ctx); err == nil {
		t.Fatal("un correo que no sale tiene que decirse")
	}
	mail.err = nil
	check(time.Minute, 6) // no salieron el aviso del disco ni el de que el respaldo ya está: se reintentan

	for _, queue := range []string{jobs.QueueWebhooks, jobs.QueueCommon} {
		if _, err := v.Pool.Exec(ctx, `INSERT INTO river_job (kind, state, attempt, max_attempts, finalized_at, args, queue)
			VALUES ('index_symbols', 'discarded', 3, 3, $1, '{}', $2)`, *now, queue); err != nil {
			t.Fatal(err)
		}
	}
	check(time.Minute, 7)
	if body := mail.bodies[6]; !strings.Contains(body, "- index_symbols: 1\n") || strings.Contains(body, "ejemplo.test") {
		t.Fatalf("el aviso de trabajos: %q", body)
	}
}

func TestJigdAvisaSoloSiSigueCaidoYPorWebhook(t *testing.T) {
	v, mail, now := nuevaVigia(t)
	var down error
	v.Jigd = func(context.Context) error { return down }
	var hooks []string
	var hookErr error
	v.Webhook = func(_ context.Context, key, _, _ string) error {
		if hookErr != nil {
			return hookErr
		}
		hooks = append(hooks, key)
		return nil
	}
	down = errors.New("sin socket")
	revisar(t, v, mail, now, 0, 0) // aún puede ser un reinicio
	revisar(t, v, mail, now, shortGrace, 1)
	if len(hooks) != 1 || hooks[0] != Jigd {
		t.Fatalf("webhook: %q", hooks)
	}
	down = nil
	revisar(t, v, mail, now, time.Minute, 2) // ya responde
	down = errors.New("sin socket")
	revisar(t, v, mail, now, 25*time.Hour, 2) // vuelve a contar el margen desde cero
	mail.err = errors.New("el correo tampoco")
	revisar(t, v, mail, now, shortGrace, 2) // salió por el webhook: el turno queda tomado
	revisar(t, v, mail, now, time.Minute, 2)
	if len(hooks) != 3 {
		t.Fatalf("webhook: %q", hooks)
	}
}

func TestSinCanalesNoSeAnotaNada(t *testing.T) {
	v, _, _ := nuevaVigia(t)
	v.Mail = nil
	v.Disco = func() (int, error) { return 99, nil }
	if err := v.Revisar(context.Background()); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := v.Pool.QueryRow(context.Background(), `SELECT count(*) FROM instance_settings WHERE key = 'alerta:disco'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("turno tomado sin nadie a quien avisar: %d %v", n, err)
	}
}

func TestMirar(t *testing.T) {
	v, mail, now := nuevaVigia(t)
	v.Memoria = func() (int, error) { return 0, errors.New("no es Linux") }
	v.Certificado = func(context.Context) (time.Time, error) { return now.Add(3 * 24 * time.Hour), nil }
	v.CorreoFallos = func() (int, time.Time) { return mailFailures, *now }
	got := map[string]Estado{}
	for _, s := range v.Mirar(context.Background()) {
		got[s.Clave] = s.Estado
	}
	want := map[string]Estado{Base: Bien, Cola: Bien, Trabajos: Bien, RespaldoAtrasado: SinDato, Memoria: SinDato, Certificado: Mal, Correo: Mal}
	for k, e := range want {
		if got[k] != e {
			t.Errorf("%s: %q, quería %q", k, got[k], e)
		}
	}
	if len(mail.subjects) != 0 {
		t.Fatal("mirar no avisa")
	}
}

func TestSitioYCopiaFueraDelRespaldo(t *testing.T) {
	v, mail, now := nuevaVigia(t)
	state := Respaldo{Known: true, Last: *now, OffsiteFailed: true, Room: "quedan 3 días de sitio para respaldos"}
	v.Respaldos = func(time.Time) Respaldo { return state }
	revisar(t, v, mail, now, 0, 2)
	all := strings.Join(mail.bodies, "\n")
	if !strings.Contains(all, "fuera de esta máquina") || !strings.Contains(all, "quedan 3 días") {
		t.Fatalf("avisos: %q", mail.bodies)
	}
}

func TestLoQueCortaElServicioVuelveAAvisarEnUnaHora(t *testing.T) {
	v, mail, now := nuevaVigia(t)
	down := errors.New("sin socket")
	var err error
	v.Jigd = func(context.Context) error { return err }
	err = down
	revisar(t, v, mail, now, 0, 0)
	revisar(t, v, mail, now, shortGrace, 1)
	err = nil
	revisar(t, v, mail, now, time.Minute, 2)
	err = down
	revisar(t, v, mail, now, againOutage, 2)
	revisar(t, v, mail, now, shortGrace, 3)
}

func TestLaBaseCaidaAvisaPorCorreoConLasDireccionesConocidas(t *testing.T) {
	v, mail, now := nuevaVigia(t)
	revisar(t, v, mail, now, 0, 0) // aprende a quién escribir
	v.Pool.Close()
	_ = v.Revisar(context.Background())
	*now = now.Add(shortGrace)
	if err := v.Revisar(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(mail.subjects) != 1 || !strings.Contains(mail.subjects[0], "base de datos") {
		t.Fatalf("avisos: %q", mail.subjects)
	}
}

func TestLatidoMientrasLaBaseResponde(t *testing.T) {
	v, _, _ := nuevaVigia(t)
	beats := 0
	v.Latido = func(context.Context) error { beats++; return nil }
	if err := v.Revisar(context.Background()); err != nil || beats != 1 {
		t.Fatalf("latidos: %d %v", beats, err)
	}
	v.Pool.Close()
	_ = v.Revisar(context.Background())
	if beats != 1 {
		t.Fatal("sin base no late")
	}
}

func TestCadaCertificadoAvisaPorSuLado(t *testing.T) {
	v, mail, now := nuevaVigia(t)
	v.Certificado = func(context.Context) (time.Time, error) { return now.Add(90 * 24 * time.Hour), nil }
	v.Otros = []OtroCertificado{{Clave: "certificado_sitios", Nombre: "Certificado de los sitios",
		Vence: func(context.Context) (time.Time, error) { return now.Add(24 * time.Hour), nil }}}
	revisar(t, v, mail, now, 0, 0)
	revisar(t, v, mail, now, longGrace, 1)
	if !strings.Contains(mail.subjects[0], "certificado de los sitios") {
		t.Fatalf("asunto: %q", mail.subjects[0])
	}
	if got := v.Gauges(context.Background()); len(got) != 1 || got[0].Value > float64(now.Add(25*time.Hour).Unix()) {
		t.Fatalf("la serie es la del que antes vence: %+v", got)
	}
}

func TestAvisaDeUnPeriodicoParado(t *testing.T) {
	ctx := context.Background()
	v, _, now := nuevaVigia(t)
	cola := func() Senal {
		t.Helper()
		for _, s := range v.Mirar(ctx) {
			if s.Clave == Cola {
				return s
			}
		}
		t.Fatal("sin la comprobación de la cola")
		return Senal{}
	}
	if s := cola(); s.Estado != Bien {
		t.Fatalf("sin ninguna pasada no hay nada parado: %+v", s)
	}
	kind := jobs.StallAlertArgs{}.Kind()
	if _, err := v.Pool.Exec(ctx, `INSERT INTO river_job (kind, state, attempt, max_attempts, attempted_at, args, queue)
		VALUES ($1, 'running', 1, 3, now(), '{}', $2)`, kind, jobs.QueueCommon); err != nil {
		t.Fatal(err)
	}
	if s := cola(); s.Estado != Bien {
		t.Fatalf("una pasada reciente no es una parada: %+v", s)
	}
	*now = now.Add(jobs.PlazoPeriodico[kind] + time.Minute)
	if s := cola(); s.Estado != Mal || !strings.Contains(s.Detalle, kind) {
		t.Fatalf("pasado su plazo se dice cuál: %+v", s)
	}
}

// El freno de disco que le falta a jig se enseña (en /admin y en la API) y no manda avisos.
func TestJigSinFrenoDeDiscoSeEnseñaSinAvisar(t *testing.T) {
	v, mail, now := nuevaVigia(t)
	falta := true
	v.JigSinFreno = func() bool { return falta }
	visto := func() bool {
		return slices.ContainsFunc(v.Mirar(context.Background()), func(s Senal) bool { return s.Clave == FrenoDeJig && s.Estado == Mal })
	}
	revisar(t, v, mail, now, 0, 0)
	revisar(t, v, mail, now, 48*time.Hour, 0)
	if !visto() {
		t.Fatal("no se enseña")
	}
	if falta = false; visto() {
		t.Fatal("sigue a la vista con el freno puesto")
	}
}

// El buscador que se pide al motor y no está se enseña sin avisar; si no se sabe, no se dice nada.
func TestBuscadorQueElMotorNoAtiendeSeEnseñaSinAvisar(t *testing.T) {
	v, mail, now := nuevaVigia(t)
	serves, unknown := false, error(nil)
	v.Buscador = func(context.Context) (bool, error) { return serves, unknown }
	visto := func() bool {
		return slices.ContainsFunc(v.Mirar(context.Background()), func(s Senal) bool { return s.Clave == Buscador && s.Estado == Mal })
	}
	revisar(t, v, mail, now, 0, 0)
	revisar(t, v, mail, now, 48*time.Hour, 0)
	if !visto() {
		t.Fatal("no se enseña")
	}
	if unknown = errors.New("no contesta"); visto() {
		t.Fatal("se da por ausente sin saberlo")
	}
	if serves, unknown = true, nil; visto() {
		t.Fatal("sigue a la vista con el buscador puesto")
	}
}

// Con todo bien y nada abierto, cerrar avisos no escribe: se lee una vez cuáles hay.
func TestSinAvisosAbiertosNoEscribe(t *testing.T) {
	v, _, _ := nuevaVigia(t)
	pool, consultas := dbtest.Contado(t, v.Pool)
	v.Pool = pool
	if err := v.Revisar(context.Background()); err != nil {
		t.Fatal(err)
	}
	if q := consultas.Tomar("UPDATE instance_settings"); len(q) != 0 {
		t.Fatalf("escribió %d veces: %q", len(q), q)
	}
}

// Sin base, el aviso de la base es lo único que sale: con el disco lleno tiene que decirlo. Y el disco de PostgreSQL, que
// desde aquí no se mide, se ve cuando él contesta que no le queda.
func TestDiscoLlenoYDiscoDeLaBase(t *testing.T) {
	v, mail, now := nuevaVigia(t)
	v.Disco = func() (int, error) { return 40, nil }
	var said time.Time
	v.BaseSinSitio = func() time.Time { return said }
	disco := func() Senal {
		t.Helper()
		for _, s := range v.Mirar(context.Background()) {
			if s.Clave == Disco {
				return s
			}
		}
		t.Fatal("sin la comprobación del disco")
		return Senal{}
	}
	if s := disco(); s.Estado != Bien {
		t.Fatalf("con sitio: %+v", s)
	}
	said = *now
	if s := disco(); s.Estado != Mal || !strings.Contains(s.Detalle, "no queda disco") || !strings.Contains(s.Remedio, "PostgreSQL") {
		t.Fatalf("PostgreSQL sin disco: %+v", s)
	}
	if estado, _ := v.SondaDisco(); estado != "lleno" {
		t.Fatalf("sonda: %q", estado)
	}
	revisar(t, v, mail, now, 0, 1)
	said = time.Time{}
	v.Disco = func() (int, error) { return 99, nil }
	v.Pool.Close()
	got := v.Mirar(context.Background())
	if len(got) != 1 || !strings.Contains(got[0].Remedio, "Reiniciar no libera sitio") {
		t.Fatalf("base caída con el disco lleno: %+v", got)
	}
}
