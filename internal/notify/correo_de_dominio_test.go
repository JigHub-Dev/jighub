package notify_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// «Los avisos por correo solo a tus dominios»: al miembro de fuera del dominio no le sale nada de la organización, a quien no
// es miembro solo lo público, lo de otras organizaciones llega igual, y al apagarla vuelve a salir.
func TestCorreoSoloADominiosVerificados(t *testing.T) {
	ctx, q, org, p, users := setup(t)
	ana, bea := users[1], users[2]
	anaMail := conCorreo(t, ctx, q, ana) // @ejemplo.test, fuera
	beaMail := "bea@acme.test"
	if err := q.SetUserEmail(ctx, store.SetUserEmailParams{ID: bea.ID, Email: &beaMail}); err != nil {
		t.Fatal(err)
	}
	dora, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "dora", DisplayName: "Dora"})
	if err != nil {
		t.Fatal(err)
	}
	doraMail := conCorreo(t, ctx, q, dora)
	abierto, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "abierto", Name: "abierto", JigdProject: "abierto", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	otra, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	ajeno, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: otra.ID, Slug: "app", Name: "app", JigdProject: "app", Visibility: "internal"})
	if err != nil {
		t.Fatal(err)
	}
	d, err := q.CreateOrgDomain(ctx, store.CreateOrgDomainParams{OrgID: org.ID, Domain: "acme.test", Token: "reto-de-la-prueba"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.VerifyOrgDomain(ctx, d.ID); err != nil {
		t.Fatal(err)
	}
	enciende := func(on bool) {
		t.Helper()
		if err := q.SetOrgMailVerifiedDomainsOnly(ctx, store.SetOrgMailVerifiedDomainsOnlyParams{OrgID: org.ID, Activa: on}); err != nil {
			t.Fatal(err)
		}
	}
	enciende(true)

	var out []correo
	m := buzon(q, &out)
	aviso(t, ctx, q, p, ana, "mention", "1", "secreto-para-ana")
	aviso(t, ctx, q, p, bea, "mention", "2", "secreto-para-bea")
	aviso(t, ctx, q, p, dora, "mention", "3", "interno-para-dora")
	aviso(t, ctx, q, abierto, dora, "mention", "4", "publico-para-dora")
	enviar(t, ctx, m, 2)
	var to []string
	for _, c := range out {
		to = append(to, c.to)
		if strings.Contains(c.body, "interno-para-dora") || strings.Contains(c.body, "secreto-para-ana") {
			t.Fatalf("salió algo retenido: %s", c.body)
		}
	}
	slices.Sort(to)
	if !slices.Equal(to, []string{beaMail, doraMail}) {
		t.Fatalf("destinos: %v", to)
	}

	// Lo de otra organización le sigue llegando a quien no es del dominio; y «Hoy» se rehace sin lo retenido.
	if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: otra.ID, UserID: ana.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	if _, err := notify.New(q, nil, nil).Publish(ctx, notify.Event{Kind: notify.KindDayDigest, Key: notify.DayDigestKey(ana.ID, "2026-12-23"),
		Title: "tu día", Body: "secreto-del-resumen", Targets: []uuid.UUID{ana.ID}, Mail: notify.CatToday,
		Data: map[string]any{"proyectos": []uuid.UUID{p.ID, ajeno.ID}}}); err != nil {
		t.Fatal(err)
	}
	m.Resummarize = func(ctx context.Context, _ uuid.UUID, _ []byte) (string, string, bool, error) {
		if !notify.HeldFromMail(ctx, org.ID, authz.VisInternal) || notify.HeldFromMail(ctx, otra.ID, authz.VisInternal) {
			t.Error("solo se retiene lo de la organización con la regla")
		}
		return "tu día", "solo-lo-de-otra", true, nil
	}
	aviso(t, ctx, q, ajeno, ana, "mention", "5", "de-otra-organizacion")
	out = nil
	enviar(t, ctx, m, 1)
	if out[0].to != anaMail || !strings.Contains(out[0].body, "de-otra-organizacion") || !strings.Contains(out[0].body, "solo-lo-de-otra") ||
		strings.Contains(out[0].body, "secreto") {
		t.Fatalf("correo de ana: %+v", out[0])
	}

	// Apagada, sale como siempre (lo retenido antes se quedó en la web).
	enciende(false)
	aviso(t, ctx, q, p, users[0], "mention", "6", "ya-sale")
	carmenMail := conCorreo(t, ctx, q, users[0])
	out = nil
	enviar(t, ctx, m, 1)
	if out[0].to != carmenMail || !strings.Contains(out[0].body, "ya-sale") {
		t.Fatalf("apagada: %+v", out[0])
	}
}
