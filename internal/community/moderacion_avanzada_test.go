package community_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/community"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// maintainAccess hace de ana la mantenedora y de quien está en members, miembros sin poder de moderar.
func (e *env) maintainAccess(members ...store.User) {
	e.svc.SetAccess(func(_ context.Context, u store.User, _ store.Project) (bool, bool) {
		if u.ID == e.ana.ID {
			return true, true
		}
		for _, m := range members {
			if u.ID == m.ID {
				return true, false
			}
		}
		return false, false
	})
}

func TestInteractionLimitMembersOnly(t *testing.T) {
	e := newEnv(t)
	e.maintainAccess()
	if err := e.svc.Gate(e.ctx, e.proj, e.beto, community.ActComment); err != nil {
		t.Fatalf("sin límite todos participan: %v", err)
	}
	if _, err := e.svc.SetLimit(e.ctx, e.proj, e.bot, community.LimitMembersOnly, "24h", 0, ""); err == nil {
		t.Fatal("un agente no pone límites")
	}
	l, err := e.svc.SetLimit(e.ctx, e.proj, e.ana, community.LimitMembersOnly, "24h", 0, "oleada de spam")
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Until(l.ExpiresAt); d < 23*time.Hour || d > 25*time.Hour {
		t.Fatalf("vence en %v, quiero 24 h", d)
	}
	for _, act := range []community.Action{community.ActComment, community.ActPropose, community.ActDiscussion, community.ActStar} {
		err := e.svc.Gate(e.ctx, e.proj, e.beto, act)
		if err == nil || !community.IsUser(err) || !strings.Contains(err.Error(), "UTC") {
			t.Fatalf("%s: el mensaje debe decir hasta cuándo: %v", act, err)
		}
	}
	if err := e.svc.Star(e.ctx, e.beto, e.proj); err == nil {
		t.Error("un límite frena destacar")
	}
	if _, err := e.svc.OpenDiscussion(e.ctx, community.NewDiscussion{Project: e.proj, Author: e.beto, Category: "general", Title: "Hola, ¿qué tal?"}); err == nil {
		t.Error("un límite frena abrir discusiones")
	}
	if err := e.svc.Gate(e.ctx, e.proj, e.ana, community.ActComment); err != nil {
		t.Errorf("quien mantiene queda fuera del límite: %v", err)
	}
	// Reportar nunca se limita.
	if _, err := e.svc.Report(e.ctx, community.ReportInput{Reporter: e.beto, Kind: "user", TargetID: e.ana.ID.String(), TargetUser: &e.ana.ID, Reason: "spam"}); err != nil {
		t.Errorf("reportar sigue abierto: %v", err)
	}
	// Un miembro con rol no se limita.
	e.maintainAccess(e.beto)
	if err := e.svc.Gate(e.ctx, e.proj, e.beto, community.ActComment); err != nil {
		t.Errorf("quien tiene un rol participa: %v", err)
	}
	// Quitarlo antes de tiempo.
	e.maintainAccess()
	if had, err := e.svc.LiftLimit(e.ctx, e.proj, e.ana); err != nil || !had {
		t.Fatalf("quitar: %v %v", had, err)
	}
	if err := e.svc.Gate(e.ctx, e.proj, e.beto, community.ActComment); err != nil {
		t.Errorf("sin límite vuelve a participar: %v", err)
	}
	if had, _ := e.svc.LiftLimit(e.ctx, e.proj, e.ana); had {
		t.Error("ya no había nada que quitar")
	}
	hist, err := e.svc.LimitHistory(e.ctx, e.proj.ID, 5)
	if err != nil || len(hist) != 1 || hist[0].LiftedAt == nil || hist[0].LiftedBy != "ana" || hist[0].By != "ana" {
		t.Fatalf("historial = %+v %v", hist, err)
	}
}

func TestInteractionLimitExpiresAndReplaces(t *testing.T) {
	e := newEnv(t)
	e.maintainAccess()
	if _, err := e.svc.SetLimit(e.ctx, e.proj, e.ana, community.LimitMembersOnly, "24h", 0, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.SetLimit(e.ctx, e.proj, e.ana, "inventado", "24h", 0, ""); err == nil {
		t.Error("una categoría desconocida no vale")
	}
	if _, err := e.svc.SetLimit(e.ctx, e.proj, e.ana, community.LimitMembersOnly, "2d", 0, ""); err == nil {
		t.Error("un plazo fuera de la lista no vale")
	}
	// Se vence solo.
	if _, err := e.pool.Exec(e.ctx, `UPDATE interaction_limits SET created_at = now() - interval '2 hours', expires_at = now() - interval '1 hour'`); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Gate(e.ctx, e.proj, e.beto, community.ActComment); err != nil {
		t.Fatalf("un límite vencido no frena: %v", err)
	}
	if _, err := e.svc.ActiveLimit(e.ctx, e.proj.ID); err == nil {
		t.Error("no debería haber un límite vigente")
	}
	// Poner otro reemplaza al vigente: solo queda uno activo.
	if _, err := e.svc.SetLimit(e.ctx, e.proj, e.ana, community.LimitMembersOnly, "7d", 0, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.SetLimit(e.ctx, e.proj, e.ana, community.LimitNoLands, "1m", 0, ""); err != nil {
		t.Fatal(err)
	}
	act, err := e.svc.ActiveLimit(e.ctx, e.proj.ID)
	if err != nil || act.Kind != community.LimitNoLands {
		t.Fatalf("vigente = %+v %v", act, err)
	}
	var n int
	if err := e.pool.QueryRow(e.ctx, `SELECT count(*) FROM interaction_limits WHERE lifted_at IS NULL AND expires_at > now()`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("límites vigentes = %d %v", n, err)
	}
}

func TestInteractionLimitNoLandsAndNewcomers(t *testing.T) {
	e := newEnv(t)
	e.maintainAccess()
	if _, err := e.svc.SetLimit(e.ctx, e.proj, e.ana, community.LimitNoLands, "7d", 0, ""); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Gate(e.ctx, e.proj, e.beto, community.ActComment); err == nil {
		t.Fatal("beto no ha entrado nada: queda limitado")
	}
	// Un land de beto lo libera; también uno del agente de su responsable.
	e.land(t, e.proj, 1, "beto", "beto", "t1", time.Hour)
	if err := e.svc.Gate(e.ctx, e.proj, e.beto, community.ActComment); err != nil {
		t.Fatalf("con un land participa: %v", err)
	}
	cora, _ := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "cora", DisplayName: "cora"})
	robot, _ := e.q.CreateAgent(e.ctx, store.CreateAgentParams{Handle: "robot-cora", DisplayName: "robot-cora", ResponsibleUserID: &cora.ID})
	if err := e.svc.Gate(e.ctx, e.proj, robot, community.ActComment); err == nil {
		t.Fatal("el agente de cora no ha entrado nada")
	}
	e.land(t, e.proj, 2, "robot-cora", "cora", "t2", time.Hour)
	if err := e.svc.Gate(e.ctx, e.proj, robot, community.ActComment); err != nil {
		t.Fatalf("el land de su agente cuenta para la familia: %v", err)
	}
	if err := e.svc.Gate(e.ctx, e.proj, cora, community.ActComment); err != nil {
		t.Fatalf("y para su responsable: %v", err)
	}

	// Recién llegados: cuenta joven o reputación «nuevo».
	if _, err := e.svc.SetLimit(e.ctx, e.proj, e.ana, community.LimitNewcomers, "24h", 14, ""); err != nil {
		t.Fatal(err)
	}
	dani, _ := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "dani", DisplayName: "dani"})
	if err := e.svc.Gate(e.ctx, e.proj, dani, community.ActComment); err == nil {
		t.Fatal("una cuenta de hoy es recién llegada")
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE users SET created_at = now() - interval '60 days' WHERE id = $1`, dani.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Gate(e.ctx, e.proj, dani, community.ActComment); err == nil {
		t.Fatal("una cuenta vieja sin trayectoria tiene reputación «nuevo»")
	}
	for i := int64(10); i < 22; i++ {
		e.land(t, e.proj, i, "dani", "dani", "t", time.Hour)
	}
	if _, err := e.svc.RecomputeReputation(e.ctx, dani.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Gate(e.ctx, e.proj, dani, community.ActComment); err != nil {
		t.Fatalf("cuenta vieja con trayectoria participa: %v", err)
	}
	if _, err := e.svc.SetLimit(e.ctx, e.proj, e.ana, community.LimitNewcomers, "24h", 365, ""); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Gate(e.ctx, e.proj, dani, community.ActComment); err == nil {
		t.Fatal("con 365 días la cuenta de dani cuenta como nueva")
	}
}

// modTeam deja a ana como dueña de la organización, a cora como mantenedora y a dani como una cuenta cualquiera.
func (e *env) modTeam(t *testing.T) (cora, dani store.User) {
	t.Helper()
	mk := func(h string) store.User {
		u, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: h, DisplayName: h})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	cora, dani = mk("cora"), mk("dani")
	if err := e.q.AddOrgMember(e.ctx, store.AddOrgMemberParams{OrgID: e.org.ID, UserID: e.ana.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(e.ctx, store.AddOrgMemberParams{OrgID: e.org.ID, UserID: cora.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	e.svc.SetAccess(func(_ context.Context, u store.User, _ store.Project) (bool, bool) {
		return u.ID == e.ana.ID || u.ID == cora.ID, u.ID == e.ana.ID || u.ID == cora.ID
	})
	return cora, dani
}

func TestSanctionsScaleAndEffects(t *testing.T) {
	e := newEnv(t)
	cora, dani := e.modTeam(t)
	sanction := func(by, target store.User, level, dur, note string) (store.Sanction, error) {
		return e.svc.Sanction(e.ctx, community.SanctionInput{ProjectID: e.proj.ID, By: by, Target: target, Level: level, Duration: dur, Note: note})
	}
	marks := func(u store.User) int {
		r, err := e.svc.Reputation(e.ctx, u.ID)
		if err != nil {
			t.Fatal(err)
		}
		return r.MarksTo
	}
	if _, err := sanction(e.ana, dani, community.StepWarn, "", " "); err == nil {
		t.Error("la nota es obligatoria: la persona la va a leer")
	}
	if _, err := sanction(e.bot, dani, community.StepWarn, "", "no"); err == nil {
		t.Error("un agente no sanciona")
	}
	if _, err := sanction(e.ana, e.bot, community.StepWarn, "", "tu propio agente"); err == nil {
		t.Error("nadie se sanciona a sí mismo ni a su agente")
	}
	if _, err := sanction(e.ana, cora, community.StepWarn, "", "mantenedora"); err == nil {
		t.Error("no se sanciona a quien mantiene el proyecto")
	}
	if _, err := sanction(e.ana, dani, community.StepLimit, "", "sin plazo"); err == nil {
		t.Error("un límite pide plazo")
	}

	// Aviso: queda registrado y resta, pero no corta nada.
	w, err := sanction(e.ana, dani, community.StepWarn, "", "Cuida el tono en las issues.")
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := e.svc.BlockedInProject(e.ctx, e.proj.ID, dani); b || marks(dani) != -5 || w.Weight != -5 {
		t.Fatalf("aviso: bloqueado=%v marcas=%d peso=%d", b, marks(dani), w.Weight)
	}
	// Límite: corta mientras dura y se acaba solo.
	l, err := sanction(e.ana, dani, community.StepLimit, "24h", "Una semana de calma.")
	if err != nil || l.ExpiresAt.Time.Before(time.Now().Add(23*time.Hour)) {
		t.Fatalf("límite: %+v %v", l, err)
	}
	if b, _ := e.svc.BlockedInProject(e.ctx, e.proj.ID, dani); !b {
		t.Fatal("el límite corta la participación")
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE project_blocks SET expires_at = now() - interval '1 minute' WHERE project_id = $1`, e.proj.ID); err != nil {
		t.Fatal(err)
	}
	if b, _ := e.svc.BlockedInProject(e.ctx, e.proj.ID, dani); b {
		t.Fatal("un límite vencido ya no corta")
	}
	// Bloqueo: sin fecha de fin, alcanza a los agentes de la persona.
	if _, err := sanction(e.ana, dani, community.StepBlock, "", "Reincidencia."); err != nil {
		t.Fatal(err)
	}
	robot, _ := e.q.CreateAgent(e.ctx, store.CreateAgentParams{Handle: "robot-dani", DisplayName: "robot-dani", ResponsibleUserID: &dani.ID})
	if b, _ := e.svc.BlockedInProject(e.ctx, e.proj.ID, robot); !b {
		t.Fatal("el bloqueo alcanza a los agentes de la persona")
	}
	if got := marks(dani); got != -5-15-30 {
		t.Fatalf("marcas = %d, quiero -50", got)
	}
	// Quitar el bloqueo a mano levanta la sanción y libera.
	if changed, err := e.svc.UnblockInProject(e.ctx, e.ana, e.proj.ID, dani.ID, "ya aprendió"); err != nil || !changed {
		t.Fatalf("quitar el bloqueo: %v %v", changed, err)
	}
	if changed, err := e.svc.UnblockInProject(e.ctx, e.ana, e.proj.ID, dani.ID, "otra vez"); err != nil || changed {
		t.Fatalf("sin bloqueo no cambia nada: %v %v", changed, err)
	}
	if b, _ := e.svc.BlockedInProject(e.ctx, e.proj.ID, dani); b {
		t.Fatal("desbloqueada")
	}
	rows, _ := e.svc.SanctionsOf(e.ctx, e.proj.ID, robot)
	if len(rows) != 3 || rows[0].Active || !rows[0].Lifted || rows[0].LiftReason != "ya aprendió" {
		t.Fatalf("la historia queda, con la sanción levantada: %+v", rows)
	}
	if got := marks(dani); got != -50 {
		t.Fatalf("quitar a mano no devuelve reputación: %d", got)
	}

	// Un proyecto sin el paso «bloqueo» no lo aplica.
	if _, err := e.svc.SetConduct(e.ctx, e.proj, e.bot, []string{community.StepWarn}, ""); err == nil {
		t.Error("un agente no declara el código de conducta")
	}
	if _, err := e.svc.SetConduct(e.ctx, e.proj, e.ana, nil, ""); err == nil {
		t.Error("hace falta al menos un paso")
	}
	if _, err := e.svc.SetConduct(e.ctx, e.proj, e.ana, []string{community.StepWarn, community.StepLimit}, "Primero avisamos."); err != nil {
		t.Fatal(err)
	}
	if _, err := sanction(e.ana, dani, community.StepBlock, "", "ya no se usa"); err == nil || !strings.Contains(err.Error(), "no usa el paso") {
		t.Errorf("el paso apagado no se aplica: %v", err)
	}
	c, _ := e.svc.ConductOf(e.ctx, e.proj.ID)
	if len(c.Steps) != 2 || c.Note != "Primero avisamos." || c.Has(community.StepBlock) {
		t.Errorf("conducta = %+v", c)
	}
}

func TestAppealsAreResolvedByAnotherPerson(t *testing.T) {
	e := newEnv(t)
	cora, dani := e.modTeam(t)
	var got []string
	e.svc.SetEvents(community.Events{
		Sanction:       func(_ context.Context, s store.Sanction) { got = append(got, "sancion") },
		Appeal:         func(_ context.Context, a store.Appeal, s store.Sanction) { got = append(got, "apelacion") },
		AppealResolved: func(_ context.Context, a store.Appeal, s store.Sanction) { got = append(got, "resuelta:"+a.State) },
	})
	sn, err := e.svc.Sanction(e.ctx, community.SanctionInput{ProjectID: e.proj.ID, By: e.ana, Target: dani, Level: community.StepBlock, Note: "Spam repetido."})
	if err != nil {
		t.Fatal(err)
	}
	robot, _ := e.q.CreateAgent(e.ctx, store.CreateAgentParams{Handle: "robot-dani", DisplayName: "robot-dani", ResponsibleUserID: &dani.ID})
	if _, err := e.svc.Appeal(e.ctx, sn.ID, robot, "yo apelo"); err == nil {
		t.Error("un agente no apela: lo hace su responsable")
	}
	if _, err := e.svc.Appeal(e.ctx, sn.ID, cora, "no es mía"); !errors.Is(err, community.ErrNotFound) {
		t.Errorf("solo apela la persona sancionada: %v", err)
	}
	if _, err := e.svc.Appeal(e.ctx, sn.ID, dani, "  "); err == nil {
		t.Error("la apelación necesita texto")
	}
	ap, err := e.svc.Appeal(e.ctx, sn.ID, dani, "Fue un error de mi script, ya lo arreglé.")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Appeal(e.ctx, sn.ID, dani, "otra vez"); err == nil {
		t.Error("una apelación por sanción")
	}
	// Quien la puso no la resuelve mientras haya otra persona que pueda.
	if _, _, err := e.svc.ResolveAppeal(e.ctx, ap.ID, e.ana, true, "me arrepiento"); err == nil {
		t.Fatal("quien puso la sanción no decide sobre su apelación")
	}
	if _, _, err := e.svc.ResolveAppeal(e.ctx, ap.ID, e.beto, true, "no soy moderador"); err == nil {
		t.Fatal("quien no modera no resuelve")
	}
	if _, _, err := e.svc.ResolveAppeal(e.ctx, ap.ID, cora, true, ""); err == nil {
		t.Fatal("el motivo es obligatorio: la persona lo lee")
	}
	// Rechazar deja todo como estaba.
	rej, _, err := e.svc.ResolveAppeal(e.ctx, ap.ID, cora, false, "El spam sigue en #4.")
	if err != nil || rej.State != "rechazada" {
		t.Fatalf("rechazar: %+v %v", rej, err)
	}
	if b, _ := e.svc.BlockedInProject(e.ctx, e.proj.ID, dani); !b {
		t.Fatal("rechazada: sigue bloqueada")
	}
	if _, _, err := e.svc.ResolveAppeal(e.ctx, ap.ID, cora, true, "ya estaba resuelta"); err == nil {
		t.Fatal("una apelación resuelta no se resuelve otra vez")
	}
	// Aceptar: levanta, libera y devuelve los puntos.
	sn2, _ := e.svc.Sanction(e.ctx, community.SanctionInput{ProjectID: e.proj.ID, By: cora, Target: dani, Level: community.StepBlock, Note: "Otra vez."})
	before, _ := e.svc.Reputation(e.ctx, dani.ID)
	ap2, err := e.svc.Appeal(e.ctx, sn2.ID, dani, "Esta no la entiendo.")
	if err != nil {
		t.Fatal(err)
	}
	acc, lifted, err := e.svc.ResolveAppeal(e.ctx, ap2.ID, e.ana, true, "Tienes razón.")
	if err != nil || acc.State != "aceptada" || !lifted.LiftedAt.Valid {
		t.Fatalf("aceptar: %+v %+v %v", acc, lifted, err)
	}
	after, _ := e.svc.Reputation(e.ctx, dani.ID)
	if after.MarksTo != before.MarksTo+30 {
		t.Errorf("la reputación vuelve: antes %d, después %d", before.MarksTo, after.MarksTo)
	}
	// La primera sanción (la rechazada) sigue activa, así que sigue bloqueada.
	if b, _ := e.svc.BlockedInProject(e.ctx, e.proj.ID, dani); !b {
		t.Fatal("la sanción rechazada sigue vigente")
	}
	if _, err := e.svc.Appeal(e.ctx, sn2.ID, dani, "ya levantada"); err == nil {
		t.Error("no se apela una sanción levantada")
	}
	want := []string{"sancion", "apelacion", "resuelta:rechazada", "sancion", "apelacion", "resuelta:aceptada"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("eventos = %v, quiero %v", got, want)
	}
}

func TestAppealByTheOnlyModerator(t *testing.T) {
	e := newEnv(t)
	if err := e.q.AddOrgMember(e.ctx, store.AddOrgMemberParams{OrgID: e.org.ID, UserID: e.ana.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	e.svc.SetAccess(func(_ context.Context, u store.User, _ store.Project) (bool, bool) {
		return u.ID == e.ana.ID, u.ID == e.ana.ID
	})
	sn, err := e.svc.Sanction(e.ctx, community.SanctionInput{ProjectID: e.proj.ID, By: e.ana, Target: e.beto, Level: community.StepWarn, Note: "Cuidado."})
	if err != nil {
		t.Fatal(err)
	}
	ap, err := e.svc.Appeal(e.ctx, sn.ID, e.beto, "No estoy de acuerdo.")
	if err != nil {
		t.Fatal(err)
	}
	p, _ := e.q.GetProjectByID(e.ctx, e.proj.ID)
	if ids, alone, err := e.svc.AppealReviewers(e.ctx, p, sn); err != nil || !alone || len(ids) != 1 || ids[0] != e.ana.ID {
		t.Fatalf("sin nadie más, la resuelve quien la puso: %v %v %v", ids, alone, err)
	}
	if _, _, err := e.svc.ResolveAppeal(e.ctx, ap.ID, e.ana, false, "Se queda."); err != nil {
		t.Fatalf("una instalación de una sola persona no se atasca: %v", err)
	}
}

func TestReportEventsAndLimitResolution(t *testing.T) {
	e := newEnv(t)
	_, dani := e.modTeam(t)
	var opened, closed int
	e.svc.SetEvents(community.Events{
		Report:       func(_ context.Context, r store.Report) { opened++ },
		ReportClosed: func(_ context.Context, r store.Report) { closed++ },
	})
	if _, err := e.svc.Report(e.ctx, community.ReportInput{Reporter: e.beto, Kind: "user", TargetID: dani.ID.String(), TargetUser: &dani.ID, Reason: "abuso"}); err != nil {
		t.Fatal(err)
	}
	if opened != 0 {
		t.Fatal("un reporte de cuenta va a quien administra la instalación, no a un proyecto")
	}
	r, err := e.svc.Report(e.ctx, community.ReportInput{Reporter: e.beto, Kind: "comment", TargetID: uuid.NewString(), Label: "un comentario", TargetUser: &dani.ID, Project: &e.proj.ID, Reason: "abuso", Detail: "insultos"})
	if err != nil {
		t.Fatal(err)
	}
	if opened != 1 {
		t.Fatalf("el reporte de proyecto avisa una vez: %d", opened)
	}
	if _, err := e.svc.Resolve(e.ctx, r.ID, e.ana, community.ResLimit, "Una semana fuera.", "7d"); err != nil {
		t.Fatal(err)
	}
	if closed != 1 {
		t.Errorf("resolver cierra el aviso: %d", closed)
	}
	rows, _ := e.svc.SanctionsOf(e.ctx, e.proj.ID, dani)
	if len(rows) != 1 || rows[0].Level != community.StepLimit || rows[0].Expires == nil || time.Until(*rows[0].Expires) < 6*24*time.Hour {
		t.Fatalf("el reporte resuelto con límite crea la sanción con su plazo: %+v", rows)
	}
	if b, _ := e.svc.BlockedInProject(e.ctx, e.proj.ID, dani); !b {
		t.Fatal("quedó limitada")
	}
	// Sin plazo no se puede limitar: el reporte sigue abierto.
	r2, _ := e.svc.Report(e.ctx, community.ReportInput{Reporter: e.beto, Kind: "comment", TargetID: uuid.NewString(), Label: "otro", TargetUser: &dani.ID, Project: &e.proj.ID, Reason: "spam"})
	if _, err := e.svc.Resolve(e.ctx, r2.ID, e.ana, community.ResLimit, "sin plazo"); err == nil {
		t.Fatal("limitar pide plazo")
	}
	open, _ := e.q.GetReport(e.ctx, r2.ID)
	if open.State != "abierto" {
		t.Errorf("si la sanción no se pudo aplicar, el reporte sigue abierto: %s", open.State)
	}
}

// El cupo diario de reportes dice cuántos son y cuándo vuelve a caber uno.
func TestCupoDeReportesDiceCuandoVuelve(t *testing.T) {
	e := newEnv(t)
	var err error
	for i := 0; i < 100 && err == nil; i++ {
		_, err = e.svc.Report(e.ctx, community.ReportInput{Reporter: e.beto, Kind: "comment", TargetID: uuid.NewString(), Label: "un comentario", Reason: "spam"})
	}
	if !errors.Is(err, community.ErrQuota) || accounts.KindOf(err) != accounts.KindRate || tope.RetryIn(err) <= 0 || !strings.Contains(err.Error(), "reportes en 24 horas") {
		t.Fatalf("cupo de reportes: %v", err)
	}
}

// sinProyecto falla al leer un proyecto por su id.
type sinProyecto struct{ store.Querier }

func (sinProyecto) GetProjectByID(context.Context, uuid.UUID) (store.Project, error) {
	return store.Project{}, errors.New("base caída")
}

// La sanción necesita leer el proyecto antes de guardarse.
func TestSancionNecesitaElProyecto(t *testing.T) {
	e := newEnv(t)
	svc := community.New(e.pool, sinProyecto{e.q})
	if _, err := svc.Sanction(e.ctx, community.SanctionInput{ProjectID: e.proj.ID, By: e.ana, Target: e.beto, Level: community.StepWarn, Note: "Cuidado."}); err == nil {
		t.Fatal("sin leer el proyecto no se sanciona")
	}
	if rows, err := e.svc.SanctionsOf(e.ctx, e.proj.ID, e.beto); err != nil || len(rows) != 0 {
		t.Fatalf("no debía quedar nada: %v %v", rows, err)
	}
}
