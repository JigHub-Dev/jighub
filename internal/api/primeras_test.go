package api_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// withHeld es withIssues con roles: ana mantiene el proyecto; nadie más tiene rol.
func (f *fixture) withHeld(t *testing.T) *conv.Service {
	t.Helper()
	c := conv.New(f.pool, f.q)
	c.Member = func(_ context.Context, user, _ uuid.UUID) bool { return user == f.ana.ID }
	c.Moderators = func(context.Context, uuid.UUID) ([]uuid.UUID, error) { return []uuid.UUID{f.ana.ID}, nil }
	c.Register(conv.Kind{Name: "discussion", Label: "discusión", Subscribable: true,
		Ref: func(k string) string { return "#" + k }, Path: func(k string) string { return "/discusiones/" + k }})
	l := labels.New(f.q, c)
	f.a.SetIssues(api.IssueTools{Issues: issues.New(f.pool, f.q, c, l), Conv: c, Labels: l})
	if err := f.q.UpsertOrgMember(context.Background(), store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.ana.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	return c
}

func (f *fixture) raw(path, token string) string {
	req := httptest.NewRequest("GET", path, nil)
	req.RemoteAddr = "198.51.100.3:5555"
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, req)
	return w.Body.String()
}

func TestAPIPrimeraContribucionEnEspera(t *testing.T) {
	f := setup(t)
	f.withHeld(t)
	ctx := context.Background()
	base := "/api/v1/projects/acme/abierto"
	user := func(handle string) store.User {
		u, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	carla, dani := user("carla"), user("dani")
	// El agente tiene el rol más alto: ve la cola si su token puede, y aun así no decide.
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.bot.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectSettings)
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectSettings)
	nueva := f.token(t, carla, carla, authz.ProjectRead, authz.ProjectComment)
	otro := f.token(t, dani, dani, authz.ProjectRead, authz.ProjectComment)
	count := func(sql string) (n int) {
		t.Helper()
		if err := f.pool.QueryRow(ctx, sql).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	if code, obj, _ := f.send("POST", base+"/issues", maint, `{"title":"Base"}`); code != 201 {
		t.Fatalf("base: %d %v", code, obj)
	}
	// Apagado por omisión: quien llega nuevo participa como siempre.
	if code, obj, _ := f.send("POST", base+"/issues/1/comments", otro, `{"body":"hola"}`); code != 201 {
		t.Fatalf("apagado no retiene: %d %v", code, obj)
	}
	if code, obj, _ := f.send("GET", base+"/held", maint, ""); code != 200 || obj["enabled"] != false {
		t.Fatalf("apagado: %d %v", code, obj)
	}
	for name, tok := range map[string]string{"quien no mantiene": nueva, "un agente": bot} {
		if code, _, _ := f.send("PUT", base+"/held/settings", tok, `{"enabled":true}`); code != 403 {
			t.Fatalf("%s no pone la opción: %d", name, code)
		}
	}
	if code, obj, _ := f.send("PUT", base+"/held/settings", maint, `{"enabled":true}`); code != 204 {
		t.Fatalf("poner: %d %v", code, obj)
	}

	heldID := func(method, path, body string) string {
		t.Helper()
		code, obj, _ := f.send(method, path, nueva, body)
		if code != 409 || errCode(obj) != "held_for_review" {
			t.Fatalf("%s debe quedar en espera: %d %v", path, code, obj)
		}
		raw, _ := json.Marshal(obj)
		_, rest, found := strings.Cut(string(raw), `"held_id":"`)
		if !found {
			t.Fatalf("falta held_id: %s", raw)
		}
		id, _, _ := strings.Cut(rest, `"`)
		return id
	}
	issueID := heldID("POST", base+"/issues", `{"title":"zzsecreto titulo","body":"zzsecreto cuerpo"}`)
	commentID := heldID("POST", base+"/issues/1/comments", `{"body":"zzsecreto comentario"}`)
	if again := heldID("POST", base+"/issues/1/comments", `{"body":"zzsecreto comentario"}`); again != commentID {
		t.Fatalf("repetir no duplica: %s %s", again, commentID)
	}
	// Quien ya había participado no espera.
	if code, obj, _ := f.send("POST", base+"/issues/1/comments", otro, `{"body":"ya había escrito"}`); code != 201 {
		t.Fatalf("quien ya participó no espera: %d %v", code, obj)
	}

	// Privacidad: no está en ninguna lectura ni cuenta.
	if n := count(`SELECT count(*) FROM issues`); n != 1 {
		t.Fatalf("no se crea el issue retenido: %d", n)
	}
	if n := count(`SELECT count(*) FROM conv_comments WHERE body LIKE '%zzsecreto%'`); n != 0 {
		t.Fatalf("no se guarda el comentario retenido: %d", n)
	}
	for _, path := range []string{base + "/issues", base + "/issues?q=zzsecreto", base + "/issues/1", base + "/issues/1/comments"} {
		for name, tok := range map[string]string{"anónimo": "", "otro": otro, "maint": maint} {
			if strings.Contains(f.raw(path, tok), "zzsecreto") {
				t.Errorf("%s enseña lo retenido a %s", path, name)
			}
		}
	}
	for name, tok := range map[string]string{"otro": otro, "anónimo": ""} {
		if strings.Contains(f.raw(base+"/held", tok), "zzsecreto") {
			t.Errorf("la cola enseña lo ajeno a %s", name)
		}
	}
	for name, tok := range map[string]string{"su autora": nueva, "quien mantiene": maint, "un agente con ajustes": bot} {
		if !strings.Contains(f.raw(base+"/held", tok), "zzsecreto comentario") {
			t.Errorf("la cola no enseña lo retenido a %s", name)
		}
	}

	// Decidir es de personas que mantienen.
	for name, tok := range map[string]string{"su autora": nueva, "un agente": bot} {
		for _, op := range []string{"approve", "reject"} {
			if code, _, _ := f.send("POST", base+"/held/"+commentID+"/"+op, tok, ""); code != 403 {
				t.Errorf("%s no decide (%s): %d", name, op, code)
			}
		}
	}

	// Rechazar no borra; aprobar después publica firmado por su autora.
	if code, obj, _ := f.send("POST", base+"/held/"+issueID+"/reject", maint, `{"note":"fuera de tema"}`); code != 204 {
		t.Fatalf("rechazar: %d %v", code, obj)
	}
	if n := count(`SELECT count(*) FROM held_contributions WHERE state = 'rejected' AND body = 'zzsecreto cuerpo'`); n != 1 {
		t.Fatalf("rechazado se conserva: %d", n)
	}
	if code, obj, _ := f.send("POST", base+"/held/"+commentID+"/approve", maint, ""); code != 200 || !strings.Contains(obj["url"].(string), "/issues/1#c-") {
		t.Fatalf("aprobar: %d %v", code, obj)
	}
	if n := count(`SELECT count(*) FROM conv_comments c JOIN users u ON u.id = c.author_id WHERE u.handle = 'carla' AND c.body = 'zzsecreto comentario'`); n != 1 {
		t.Fatalf("publicado con su autora: %d", n)
	}
	if code, obj, _ := f.send("POST", base+"/held/"+commentID+"/approve", maint, ""); code != 409 {
		t.Fatalf("no se publica dos veces: %d %v", code, obj)
	}
	if n := count(`SELECT count(*) FROM held_contributions WHERE state = 'approved' AND (title <> '' OR body <> '')`); n != 0 {
		t.Fatalf("aprobado se vacía: %d", n)
	}
	// Ya participó: no vuelve a esperar.
	if code, obj, _ := f.send("POST", base+"/issues/1/comments", nueva, `{"body":"gracias"}`); code != 201 {
		t.Fatalf("tras aprobarle algo ya participa: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base+"/held/"+issueID+"/approve", maint, ""); code != 200 {
		t.Fatalf("un rechazado se puede aprobar: %d %v", code, obj)
	}
	if n := count(`SELECT count(*) FROM issues WHERE title = 'zzsecreto titulo'`); n != 1 {
		t.Fatalf("el issue aprobado: %d", n)
	}
}

func TestAPIPrimeraContribucionTopes(t *testing.T) {
	f := setup(t)
	f.withHeld(t)
	ctx := context.Background()
	base := "/api/v1/projects/acme/abierto"
	carla, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "carla", DisplayName: "carla"})
	if err != nil {
		t.Fatal(err)
	}
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectSettings)
	nueva := f.token(t, carla, carla, authz.ProjectRead, authz.ProjectComment)
	if code, obj, _ := f.send("PUT", base+"/held/settings", maint, `{"enabled":true}`); code != 204 {
		t.Fatalf("poner: %d %v", code, obj)
	}
	for _, title := range []string{"uno", "dos", "tres"} {
		if code, obj, _ := f.send("POST", base+"/issues", nueva, `{"title":"`+title+`"}`); code != 409 {
			t.Fatalf("%s: %d %v", title, code, obj)
		}
	}
	if code, obj, _ := f.send("POST", base+"/issues", nueva, `{"title":"cuatro"}`); code != 429 || errCode(obj) != "held_queue_full" {
		t.Fatalf("tres en espera como mucho: %d %v", code, obj)
	}
}

// Un solo aviso por proyecto, solo a quien puede aprobar y sin nada de lo escrito ni de quién.
func TestAPIPrimeraContribucionAvisaUnaSolaVez(t *testing.T) {
	f := setup(t)
	f.withHeld(t)
	ctx := context.Background()
	base := "/api/v1/projects/acme/abierto"
	carla, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "carla", DisplayName: "carla"})
	if err != nil {
		t.Fatal(err)
	}
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectSettings)
	nueva := f.token(t, carla, carla, authz.ProjectRead, authz.ProjectComment)
	if code, obj, _ := f.send("PUT", base+"/held/settings", maint, `{"enabled":true}`); code != 204 {
		t.Fatalf("poner: %d %v", code, obj)
	}
	count := func(sql string, args ...any) (n int) {
		t.Helper()
		if err := f.pool.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, title := range []string{"zzsecreto uno", "zzsecreto dos", "zzsecreto uno"} {
		if code, obj, _ := f.send("POST", base+"/issues", nueva, `{"title":"`+title+`"}`); code != 409 {
			t.Fatalf("%s: %d %v", title, code, obj)
		}
	}
	const mine = `SELECT count(*) FROM notifications WHERE kind = 'primera-contribucion' AND user_id = $1`
	if n := count(mine+` AND state = 'nueva' AND count = 2 AND title = '2 textos esperan tu aprobación en acme/abierto' AND body = ''`, f.ana.ID); n != 1 {
		t.Fatalf("un aviso agrupado: %d", n)
	}
	if n := count(`SELECT count(*) FROM notifications WHERE kind = 'primera-contribucion' AND user_id <> $1`, f.ana.ID); n != 0 {
		t.Fatalf("solo a quien puede aprobar: %d", n)
	}
	if n := count(`SELECT count(*) FROM notifications WHERE title LIKE '%zzsecreto%' OR title LIKE '%carla%' OR detail::text LIKE '%carla%'`); n != 0 {
		t.Fatalf("el aviso no dice qué ni quién: %d", n)
	}
	if n := count(`SELECT count(*) FROM events`); n != 0 {
		t.Fatalf("lo retenido no deja eventos: %d", n)
	}

	// Decidir corrige el número y no repone un aviso que ya se cerró; sin nada en espera se cierra.
	var ids []string
	rows, err := f.pool.Query(ctx, `SELECT id::text FROM held_contributions ORDER BY created_at`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil || len(ids) != 2 {
		t.Fatalf("en la cola: %v %v", ids, err)
	}
	if code, obj, _ := f.send("POST", base+"/held/"+ids[0]+"/reject", maint, ""); code != 204 {
		t.Fatalf("rechazar: %d %v", code, obj)
	}
	if n := count(mine+` AND state = 'nueva' AND count = 1 AND title = '1 texto espera tu aprobación en acme/abierto'`, f.ana.ID); n != 1 {
		t.Fatalf("corrige el número: %d", n)
	}
	if code, obj, _ := f.send("POST", base+"/held/"+ids[1]+"/approve", maint, ""); code != 200 {
		t.Fatalf("aprobar: %d %v", code, obj)
	}
	if n := count(mine+` AND state <> 'hecha'`, f.ana.ID); n != 0 {
		t.Fatalf("sin nada en espera se cierra: %d", n)
	}
}

// La discusión nueva y sus comentarios de quien nunca participó no existen para nadie más hasta que se aprueban.
func TestAPIPrimeraContribucionDiscusionEnEspera(t *testing.T) {
	f := setup(t)
	c := f.withHeld(t)
	f.withCommunity().First = c
	ctx := context.Background()
	base := "/api/v1/projects/acme/abierto"
	user := func(handle string) store.User {
		u, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	carla, dani := user("carla"), user("dani")
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectSettings)
	nueva := f.token(t, carla, carla, authz.ProjectRead, authz.ProjectComment)
	otro := f.token(t, dani, dani, authz.ProjectRead, authz.ProjectComment)
	count := func(sql string) (n int) {
		t.Helper()
		if err := f.pool.QueryRow(ctx, sql).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	// La de quien mantiene no espera y sirve para comentar.
	if code, obj, _ := f.send("PUT", base+"/held/settings", maint, `{"enabled":true}`); code != 204 {
		t.Fatalf("poner: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base+"/discussions", maint, `{"category":"general","title":"Base","body":"de ana"}`); code != 201 {
		t.Fatalf("quien mantiene no espera: %d %v", code, obj)
	}
	before := count(`SELECT (SELECT count(*) FROM events) + (SELECT count(*) FROM notifications) + (SELECT count(*) FROM conv_notices)`)
	for path, body := range map[string]string{
		"/discussions":            `{"category":"general","title":"zzsecreto titulo","body":"zzsecreto cuerpo"}`,
		"/discussions/1/comments": `{"body":"zzsecreto comentario"}`,
	} {
		if code, obj, _ := f.send("POST", base+path, nueva, body); code != 409 || errCode(obj) != "held_for_review" {
			t.Fatalf("%s debe quedar en espera: %d %v", path, code, obj)
		}
	}
	if n := count(`SELECT count(*) FROM discussions`); n != 1 {
		t.Fatalf("la discusión no se crea: %d", n)
	}
	if n := count(`SELECT count(*) FROM conv_comments WHERE body LIKE '%zzsecreto%'`); n != 0 {
		t.Fatalf("nada se guarda en la conversación: %d", n)
	}
	// Solo el aviso agrupado a quien mantiene: ni eventos ni otros avisos.
	if n := count(`SELECT (SELECT count(*) FROM events) + (SELECT count(*) FROM notifications) + (SELECT count(*) FROM conv_notices)`); n != before+1 {
		t.Fatalf("lo retenido no dispara nada: %d, antes %d", n, before)
	}
	for _, path := range []string{base + "/discussions", base + "/discussions?q=zzsecreto", base + "/discussions/1"} {
		for name, tok := range map[string]string{"anónimo": "", "otro": otro, "quien mantiene": maint} {
			if strings.Contains(f.raw(path, tok), "zzsecreto") {
				t.Errorf("%s enseña lo retenido a %s", path, name)
			}
		}
	}
	for name, tok := range map[string]string{"otro": otro, "anónimo": ""} {
		if strings.Contains(f.raw(base+"/held", tok), "zzsecreto") {
			t.Errorf("la cola enseña lo ajeno a %s", name)
		}
	}
	var id string
	if err := f.pool.QueryRow(ctx, `SELECT id::text FROM held_contributions WHERE kind = 'discussion'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if code, obj, _ := f.send("POST", base+"/held/"+id+"/approve", maint, ""); code != 200 || !strings.HasSuffix(obj["url"].(string), "/discusiones/2") {
		t.Fatalf("aprobar: %d %v", code, obj)
	}
	code, obj, _ := f.send("GET", base+"/discussions/2", "", "")
	if code != 200 || obj["title"] != "zzsecreto titulo" || obj["body"] != "zzsecreto cuerpo" {
		t.Fatalf("publicada con su texto: %d %v", code, obj)
	}
	if n := count(`SELECT count(*) FROM discussions d JOIN users u ON u.id = d.author_id WHERE d.number = 2 AND u.handle = 'carla'`); n != 1 {
		t.Fatalf("firmada por su autora: %d", n)
	}
	if n := count(`SELECT count(*) FROM held_contributions WHERE state = 'approved' AND title = '' AND body = '' AND result = '2'`); n != 1 {
		t.Fatalf("la fila se vacía: %d", n)
	}
	if code, obj, _ := f.send("POST", base+"/held/"+id+"/approve", maint, ""); code != 409 {
		t.Fatalf("no se publica dos veces: %d %v", code, obj)
	}
}

// La propuesta de quien nunca participó no se crea: espera con su diff, y al aprobarla se abre firmada por quien la mandó.
func TestAPIPrimeraContribucionPropuestaEnEspera(t *testing.T) {
	f := setup(t)
	c := f.withHeld(t)
	svc := proposals.New(f.pool, f.q, &apiJig{}, c, nil)
	c.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	f.a.SetProposals(api.ProposalTools{Props: svc})
	ctx := context.Background()
	base := "/api/v1/projects/acme/abierto"
	carla, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "carla", DisplayName: "carla"})
	if err != nil {
		t.Fatal(err)
	}
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectSettings)
	nueva := f.token(t, carla, carla, authz.ProjectRead, authz.ProjectComment, authz.ProjectPropose)
	count := func(sql string) (n int) {
		t.Helper()
		if err := f.pool.QueryRow(ctx, sql).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if code, obj, _ := f.send("PUT", base+"/held/settings", maint, `{"enabled":true}`); code != 204 {
		t.Fatalf("poner: %d %v", code, obj)
	}
	body := `{"title":"zzsecreto titulo","body":"zzsecreto cuerpo","files":[{"path":"a.txt","content":"zzsecreto linea\n"}]}`
	for range 2 { // repetir no duplica
		if code, obj, _ := f.send("POST", base+"/proposals", nueva, body); code != 409 || errCode(obj) != "held_for_review" {
			t.Fatalf("debe quedar en espera: %d %v", code, obj)
		}
	}
	if n := count(`SELECT count(*) FROM proposals`); n != 0 {
		t.Fatalf("la propuesta no se crea: %d", n)
	}
	if n := count(`SELECT count(*) FROM held_contributions WHERE kind = 'proposal'`); n != 1 {
		t.Fatalf("una fila en la cola: %d", n)
	}
	if strings.Contains(f.raw(base+"/proposals", ""), "zzsecreto") {
		t.Error("la lista de propuestas enseña lo retenido")
	}
	if got := f.raw(base+"/held", maint); !strings.Contains(got, "zzsecreto linea") || !strings.Contains(got, `"a.txt"`) {
		t.Errorf("quien mantiene no ve lo que va a aprobar: %s", got)
	}
	big := `{"title":"grande","files":[{"path":"b.txt","content":"` + strings.Repeat("x", conv.MaxHeldProposal) + `"}]}`
	if code, obj, _ := f.send("POST", base+"/proposals", nueva, big); code != 422 || errCode(obj) != "held_not_accepted" {
		t.Fatalf("una primera propuesta enorme no cabe: %d %v", code, obj)
	}
	var id string
	if err := f.pool.QueryRow(ctx, `SELECT id::text FROM held_contributions WHERE kind = 'proposal'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	code, obj, _ := f.send("POST", base+"/held/"+id+"/approve", maint, "")
	if code != 200 || !strings.Contains(obj["url"].(string), "/propuestas/") {
		t.Fatalf("aprobar: %d %v", code, obj)
	}
	if n := count(`SELECT count(*) FROM proposals p JOIN users u ON u.id = p.author_id WHERE u.handle = 'carla' AND p.title = 'zzsecreto titulo'`); n != 1 {
		t.Fatalf("abierta con su autora: %d", n)
	}
	if n := count(`SELECT count(*) FROM held_contributions WHERE state = 'approved' AND title = '' AND body = '' AND extra = '{}'`); n != 1 {
		t.Fatalf("la fila se vacía: %d", n)
	}
	if code, obj, _ := f.send("POST", base+"/held/"+id+"/approve", maint, ""); code != 409 {
		t.Fatalf("no se abre dos veces: %d %v", code, obj)
	}
}
