package web_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"
)

// Apagado de origen. Marcado por quien mantiene, quien no es del proyecto se ofrece (uno abierto por cuenta), un agente no
// decide, aceptar no da ningún rol, se puede retirar y en un proyecto privado no sale nada.
func TestOfrecerseAAyudar(t *testing.T) {
	m := newModEnv(t)
	ctx := context.Background()
	count := func(q string, args ...any) (n int) {
		t.Helper()
		if err := m.pool(t).QueryRow(ctx, q, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	const base = "/equipo/jig/ofrecimientos"
	offer := url.Values{"texto": {"Puedo ayudar con la documentación"}, "area": {"ayuda"}}
	send := func(who *env, path string, form url.Values) {
		t.Helper()
		expect(t, who.cpost(t, path, form), http.StatusSeeOther)
	}

	expect(t, m.other.get(t, base), http.StatusOK, "no ha marcado que busca ayuda")
	send(m.other, base, offer)
	if n := count(`SELECT count(*) FROM help_offers`); n != 0 {
		t.Fatalf("apagado nadie se ofrece: %d", n)
	}
	send(m.other, base+"/buscar", url.Values{"activo": {"si"}})
	if n := count(`SELECT count(*) FROM project_help_wanted`); n != 0 {
		t.Fatalf("lo marca quien mantiene: %d", n)
	}
	send(m.owner, base+"/buscar", url.Values{"activo": {"si"}})
	expect(t, m.other.get(t, base), http.StatusOK, "Ofrecerte")

	send(m.other, base, offer)
	send(m.other, base, offer)
	if n := count(`SELECT count(*) FROM help_offers WHERE root_id = $1 AND status = 'pendiente'`, m.beto.ID); n != 1 {
		t.Fatalf("uno abierto por cuenta y proyecto: %d", n)
	}
	if n := count(`SELECT count(*) FROM notifications n JOIN users u ON u.id = n.user_id
		WHERE n.kind = 'ofrecimiento' AND u.handle = 'ana' AND n.emailed_at IS NOT NULL`); n != 1 {
		t.Errorf("un aviso en la bandeja de quien mantiene, sin correo: %d", n)
	}
	expect(t, m.owner.get(t, base), http.StatusOK, "Puedo ayudar con la documentación", "@beto")

	var id string
	if err := m.pool(t).QueryRow(ctx, `SELECT id::text FROM help_offers WHERE root_id = $1`, m.beto.ID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	send(m.agent, base+"/"+id+"/responder", url.Values{"decision": {"aceptar"}})
	if n := count(`SELECT count(*) FROM help_offers WHERE status = 'pendiente'`); n != 1 {
		t.Fatalf("un agente no decide: %d", n)
	}
	send(m.owner, base+"/"+id+"/responder", url.Values{"decision": {"aceptar"}, "texto": {"Gracias, hablamos."}})
	if n := count(`SELECT count(*) FROM help_offers WHERE status = 'aceptada'`); n != 1 {
		t.Fatalf("aceptado: %d", n)
	}
	if n := count(`SELECT count(*) FROM project_roles WHERE user_id = $1`, m.beto.ID); n != 0 {
		t.Fatalf("aceptar no da ningún rol: %d", n)
	}
	expect(t, m.other.get(t, base), http.StatusOK, "Aceptado", "Gracias, hablamos.")

	send(m.other, base, offer)
	send(m.other, base+"/retirar", url.Values{})
	if n := count(`SELECT count(*) FROM help_offers WHERE status = 'retirada'`); n != 1 {
		t.Errorf("retirado: %d", n)
	}

	// Desde la cola de reportes se oculta con su retirada; quien mantiene lo restaura.
	send(m.other, base, offer)
	if err := m.pool(t).QueryRow(ctx, `SELECT id::text FROM help_offers WHERE root_id = $1 AND status = 'pendiente'`, m.beto.ID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	var report string
	if err := m.pool(t).QueryRow(ctx, `INSERT INTO reports (target_kind, target_id, target_label, project_id, target_user_id, reason)
		VALUES ('help-offer', $1, 'un ofrecimiento', $2, $3, 'spam') RETURNING id::text`, id, m.proj.ID, m.beto.ID).Scan(&report); err != nil {
		t.Fatal(err)
	}
	send(m.owner, "/equipo/jig/moderacion/"+report+"/resolver", url.Values{"resolucion": {"ocultado"}})
	if n := count(`SELECT count(*) FROM takedowns WHERE kind = 'help-offer' AND ref = $1 AND restored_at IS NULL`, id); n != 1 {
		t.Fatalf("la retirada del ofrecimiento: %d", n)
	}
	expect(t, m.other.get(t, base), http.StatusOK, "Mira el motivo y apela")
	expect(t, m.owner.get(t, base), http.StatusOK, "Oculto por moderación", "Restaurar")
	send(m.owner, base+"/"+id+"/responder", url.Values{"decision": {"aceptar"}})
	if n := count(`SELECT count(*) FROM help_offers WHERE id = $1 AND status = 'pendiente'`, id); n != 1 {
		t.Fatalf("lo oculto no se contesta: %d", n)
	}
	send(m.owner, base+"/"+id+"/mostrar", url.Values{})
	if n := count(`SELECT count(*) FROM takedowns WHERE kind = 'help-offer' AND ref = $1 AND restored_at IS NULL`, id); n != 0 {
		t.Fatalf("restaurado: %d", n)
	}

	// Archivado, el propio se puede retirar.
	m.sql(t, `UPDATE projects SET archived_at = now() WHERE id = $1`, m.proj.ID)
	send(m.other, base+"/retirar", url.Values{})
	if n := count(`SELECT count(*) FROM help_offers WHERE id = $1 AND status = 'retirada'`, id); n != 1 {
		t.Errorf("retirar en un proyecto archivado: %d", n)
	}

	if _, err := m.pool(t).Exec(ctx, `UPDATE projects SET visibility = 'private' WHERE id = $1`, m.proj.ID); err != nil {
		t.Fatal(err)
	}
	if w := m.other.get(t, base); w.Code != http.StatusNotFound {
		t.Errorf("de un proyecto privado no sale nada: %d", w.Code)
	}
}
