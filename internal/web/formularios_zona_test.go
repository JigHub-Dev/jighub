package web_test

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/a-h/templ"

	"jighub/internal/issues"
	"jighub/internal/tasks"
	"jighub/internal/web/vistas/vadmin"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
	"jighub/internal/web/vistas/vrevision"
)

var (
	// Un campo de una línea que escribe la persona.
	formCampoEscrito = regexp.MustCompile(`<input\b|@ui\.TextInput\(`)
	formCampoAjeno   = regexp.MustCompile(`type="(hidden|checkbox|radio|file|submit|button|reset)"`)
	// Lo que hace que sea una decisión: lleva un motivo, una nota o una fecha que la fija, su destino o su botón borran,
	// despliegan, suspenden, bloquean o publican.
	formPorCampo   = regexp.MustCompile(`(name=|Name: |ID: )"(motivo|nota|hora|hasta|dia|caduca)"`)
	formPorDestino = regexp.MustCompile(`/(borrar|retirar|bloquear|bloqueos|suspender|ocultar|publicar|cerrar|descartar|desplegar|saltar|apagar|rechazar|resolver|revertir|levantar|sitio)\b|/(vaciar|retirar)-|/en-bloque`)
	formPorBoton   = regexp.MustCompile(`Variant: "peligro"|btn-peligro|value="(publicar|borrar|aplicar)"`)
	// Donde hay que escribir el nombre exacto para confirmar, el servidor lo exige y no hace falta la pieza.
	formConNombre = regexp.MustCompile(`name="confirmar" type="text"|CuentasDatosEscribeConfirmar\.`)
	// Lo que envía un formulario o puede traer dentro un botón que lo envíe.
	formAntes = regexp.MustCompile(`<button|type="submit"|@`)
	// Lo que crea, pide o guarda una preferencia, por archivo y trozo de su etiqueta: nada de eso borra, despliega, suspende,
	// bloquea ni publica.
	formSinPieza = []string{
		`denunciar.templ|"/reportar"`,
		`repetidos.templ|recurringFormAction(vm)`,
		`solicitudes.templ|"solicitudes"`,
		`tropiezos.templ|"/resuelto"`,
		`code_varios.templ|data-anadir`,
		`congelacion.templ|"/pedir-pase"`,
		`accesos_peticiones.templ|"/pedir-acceso`,
		`avisos.templ|"/ajustes/avisos/resumen"`,
		`org_peticiones.templ|OrgJoinPath(vm.Org)) }`,
		`roles_propios.templ|"/ajustes/acceso/rol-propio"`,
		`telefono.templ|"/ajustes/telefono/"`,
		`views_cuentas.templ|"/ajustes/acceso/usuario"`,
		`views_cuentas.templ|templ.SafeURL(base) }`,
		`webhooks.templ|"/parte"`,
		`agent_hours.templ|"/horario"`,
		`propuestas.templ|propFormAction(vm)`,
		`discusiones_avanzadas.templ|"/ajustes/discusiones/"`,
		`wiki_sugerencias.templ|"/-/sugerir"`,
	}
)

// formAbre devuelve dónde acaba la etiqueta que empieza en s[i:], sin confundirse con lo que va entre llaves.
func formAbre(s string, i int) int {
	depth, quote := 0, byte(0)
	for ; i < len(s); i++ {
		switch c := s[i]; {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '`':
			quote = c
		case c == '{':
			depth++
		case c == '}':
			depth--
		case c == '>' && depth == 0:
			return i + 1
		}
	}
	return len(s)
}

// formulariosDe saca de una plantilla cada formulario que escribe: su línea, su apertura y su contenido.
func formulariosDe(s string) (out []struct {
	line       int
	open, body string
}) {
	add := func(at int, open, body string) {
		if !strings.Contains(open, `method="get"`) {
			out = append(out, struct {
				line       int
				open, body string
			}{strings.Count(s[:at], "\n") + 1, open, body})
		}
	}
	for _, m := range regexp.MustCompile(`<form[\s>]`).FindAllStringIndex(s, -1) {
		end := formAbre(s, m[0])
		body, _, _ := strings.Cut(s[end:], "</form>")
		add(m[0], s[m[0]:end], body)
	}
	for _, m := range regexp.MustCompile(`@ui\.Form\(ui\.FormProps\{.*\}\) *\{\n`).FindAllStringIndex(s, -1) {
		depth, i := 1, m[1]
		for ; i < len(s) && depth > 0; i++ {
			switch s[i] {
			case '{':
				depth++
			case '}':
				depth--
			}
		}
		add(m[0], s[m[0]:m[1]], s[m[1]:i])
	}
	return out
}

func formEscribe(body string) bool {
	for _, m := range formCampoEscrito.FindAllStringIndex(body, -1) {
		if body[m[0]] == '@' {
			return true
		}
		if !formCampoAjeno.MatchString(body[m[0]:formAbre(body, m[0])]) {
			return true
		}
	}
	return false
}

func formExento(path, open string) bool {
	return slices.ContainsFunc(formSinPieza, func(x string) bool {
		file, tag, _ := strings.Cut(x, "|")
		return filepath.Base(path) == file && strings.Contains(open, tag)
	})
}

// Los formularios que cambian el estado de algo llevan delante de su botón el mismo que el de revertir.
func TestFormulariosDeEstadoYDecision(t *testing.T) {
	ref := vbase.ProjectRef{}
	ref.Org.Slug, ref.Project.Slug = "o", "p"
	runner := vcuentas.DeviceApproveVM{}
	runner.Req.Runner = true
	agents := vbase.AgentsVM{Agents: []vbase.AgentRow{{Href: "/u/bot"}}}
	for _, c := range []struct {
		view    templ.Component
		actions []string
	}{
		{vrevision.PedidoEnsayoView(vrevision.PedidoEnsayoVM{Accion: "/o/p/pedido/deshacer", Quedan: 1}), []string{"/pedido/deshacer"}},
		{vrevision.IssueQueueView(vrevision.AgentQueueVM{Page: vbase.Page{Proj: &ref}, Base: "/o/p/issues", Triage: true, Items: []issues.QueueItem{{Number: 7, Holder: "bot"}}}),
			[]string{"/cola/reparto", "/7/soltar"}},
		{vrevision.TareasPagina(vrevision.TareasVM{Ref: ref, Rows: []vrevision.TareaRow{{CanRun: true, Def: tasks.Definition{Name: "t", Params: []tasks.Param{{Name: "destino"}}}}}}),
			[]string{"/tareas/ejecutar"}},
		{vcuentas.DeviceApprovePage(runner), []string{"/dispositivo/aprobar"}},
		{vbase.SwarmHaltSection("/o/p", vbase.SwarmHaltVM{}, true, true), []string{"/enjambre/parar"}},
		{vadmin.AgentsHaltForm(agents), []string{"/parar-todos"}},
		{vadmin.ContainPage(vadmin.ContainVM{Action: "/agentes/bot/contener", Groups: []vadmin.ContainGroup{{Steps: []vadmin.ContainStep{{
			Run: func(context.Context) (string, error) { return "", nil }}}}}}), []string{"/bot/contener"}},
		{vrevision.AgentPauseSection(vbase.AgentVM{Base: "/ajustes/agentes/bot"}), []string{"/bot/pausa"}},
		{vbase.AdminStatusPage(vbase.ServiceStatusAdminVM{}), []string{vbase.StatusAdminPath + "/incidentes"}},
		{vadmin.AdminAnnouncementPage(vadmin.AnnouncementAdminVM{}), []string{vbase.AnnounceAdminPath}},
		{vbase.OrgNoticeSection(vbase.OrgNoticeVM{Action: "/orgs/o/aviso"}), []string{"/orgs/o/aviso"}},
		{vbase.ProjectNoticeSection(vbase.PresentationVM{}), []string{"/ajustes/presentacion/aviso"}},
	} {
		var b strings.Builder
		if err := c.view.Render(context.Background(), &b); err != nil {
			t.Fatal(err)
		}
		for _, action := range c.actions {
			open := regexp.MustCompile(`<form[^>]* action="[^"]*` + regexp.QuoteMeta(action) + `"[^>]*>`).FindStringIndex(b.String())
			if open == nil {
				t.Errorf("%s: no está el formulario", action)
				continue
			}
			form, _, _ := strings.Cut(b.String()[open[1]:], "</form>")
			// El primero que envía: un <button> que no sea type="button" o un <input type="submit">.
			var first string
			for _, tag := range regexp.MustCompile(`<button[^>]*>(</button>)?|<input[^>]* type="submit"[^>]*>`).FindAllString(form, -1) {
				if !strings.Contains(tag, `type="button"`) {
					first = tag
					break
				}
			}
			if first != envioApagado {
				t.Errorf("%s: el primer botón de envío es %q", action, first)
			}
			if !strings.Contains(form, `name="motivo"`) && !strings.Contains(form, "<input class=\"entrada\"") {
				t.Errorf("%s: se esperaba la variante con campo de texto", action)
			}
		}
	}

	// Y ninguna plantilla se queda fuera: la lista de arriba mira lo que se pinta, esto recorre todos los formularios.
	found := 0
	err := fs.WalkDir(os.DirFS("."), "vistas", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".templ") {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, f := range formulariosDe(string(src)) {
			decides := formPorCampo.MatchString(f.body) || formPorDestino.MatchString(f.open) || formPorBoton.MatchString(f.body)
			if !decides || !formEscribe(f.body) || formConNombre.MatchString(f.body) || formExento(path, f.open) {
				continue
			}
			found++
			before, _, ok := strings.Cut(f.body, envioApagado)
			// Lo de otra rama de un if no cuenta: solo lo que se pinta junto a la pieza.
			if i := strings.LastIndex(before, "} else {"); i >= 0 {
				before = before[i:]
			}
			if !ok || formAntes.MatchString(before) {
				t.Errorf("%s:%d: el formulario debe empezar con %s", path, f.line, envioApagado)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// Si de pronto casi no encuentra ninguno, lo roto es la búsqueda.
	if found < 60 {
		t.Errorf("solo %d formularios de decisión", found)
	}
}
