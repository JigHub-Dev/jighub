package mcpsrv

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/ansi"
	"jighub/internal/espera"
	"jighub/internal/logview"
	"jighub/internal/tokens"
)

// wait_for es «jh esperar» (internal/terminal/esperas*.go): las mismas condiciones de éxito y de fallo, pero con la espera
// partida en llamadas cortas. Cada llamada mira, hace pausas y contesta «cumplido», «no se cumplirá» o «todavía no». Lo que
// «jh» recuerda entre vistazos (la versión, lo que ya había) va y vuelve en «since». Entre consultas no queda abierta ninguna
// conexión con la base ni memoria apartada.

const (
	// waitMax es lo más que dura una llamada: por debajo del minuto que suelen dar los clientes MCP.
	waitMax      = 50 * time.Second
	waitPace     = 20 * time.Second
	proposalPace = 30 * time.Second // cada vistazo son tres peticiones
	turnPace     = time.Minute
	// waitFailures son los fallos seguidos del servidor antes de rendirse, como «jh».
	waitFailures = 3
	waitPages    = 10 // de 100: con más no se puede decir que todo esté bien
	// Las esperas a la vez: por cuenta y en todo el servidor. Pasado el tope se mira una vez y se contesta sin pausa.
	waitsPerAccount = 8
	waitsTotal      = 256
)

type waitGate struct {
	mu    sync.Mutex
	by    map[uuid.UUID]int
	total int
}

var waiting = waitGate{by: map[uuid.UUID]int{}}

// enter ocupa un sitio; con ok falso no queda ninguno. leave se llama siempre.
func (g *waitGate) enter(account uuid.UUID) (leave func(), ok bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.by[account] >= waitsPerAccount || g.total >= waitsTotal {
		return func() {}, false
	}
	g.by[account]++
	g.total++
	return func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		if g.by[account]--; g.by[account] <= 0 {
			delete(g.by, account)
		}
		g.total--
	}, true
}

type waitForInput struct {
	For        string `json:"for" jsonschema:"proposal (unir o entrar), change (checks de un @N), green (@N verificado o tronco otra vez verde), held, queue (tarea libre), plan, issue (se cierre; con comment, un comentario), review, answer (ask_question), discussion, deployment, path, event, task (ejecución), release (versión publicada y sus archivos, también programada), marker (se mueve), export (del proyecto), issue_export, issue_archive (zip subido), issue_import, backport (llega a los troncos de versión pedidos) o turn (poder entrar)"`
	Project    string `json:"project" jsonschema:"org/proyecto"`
	Number     int    `json:"number,omitempty" jsonschema:"con proposal, backport y discussion: su número; con issue: el del issue; con plan: el del issue padre"`
	Change     uint64 `json:"change,omitempty" jsonschema:"con change, review y green: el N de @N"`
	ID         string `json:"id,omitempty" jsonschema:"answer: el de ask_question; deployment, task, export, issue_export y issue_archive: su id; issue_import: su id, o vacío para la última; held: como A3"`
	Tag        string `json:"tag,omitempty" jsonschema:"con release: la etiqueta de la versión; con marker: el nombre del marcador"`
	Finished   bool   `json:"finished,omitempty" jsonschema:"con deployment: espera a que termine bien, no a que pueda empezar"`
	Types      string `json:"types,omitempty" jsonschema:"con event: tipos separados por comas, como wiki.edited,conversation.*; vacío es cualquiera"`
	Comment    bool   `json:"comment,omitempty" jsonschema:"con proposal, discussion e issue: espera a que llegue un comentario (en proposal, o una revisión)"`
	Until      string `json:"until,omitempty" jsonschema:"con proposal: dependencies (que entre aquello de lo que depende) o tests (que aprueben correr sus pruebas); vacío, que se pueda unir"`
	Path       string `json:"path,omitempty" jsonschema:"con path: el archivo o la carpeta del tronco principal"`
	Full       bool   `json:"full,omitempty" jsonschema:"con green y change: con la batería entera"`
	Trunk      string `json:"trunk,omitempty" jsonschema:"con green, held y marker: el tronco, si no es principal; con backport, solo ese"`
	FromPerson bool   `json:"from_person,omitempty" jsonschema:"con review: el visto bueno de un agente no cuenta"`
	MaxSeconds int    `json:"max_seconds,omitempty" jsonschema:"cuánto puede durar esta llamada; 50 si no se dice, y nunca más"`
	Since      string `json:"since,omitempty" jsonschema:"el since del «todavía no»"`
	Agent      string `json:"agent,omitempty" jsonschema:"el nombre que usas en JIG_AGENT: así la espera termina si una persona te manda un recado; con un token de agente sobra"`
	Doing      string `json:"doing,omitempty" jsonschema:"en qué vas, en una línea para el enjambre"`
	Stuck      bool   `json:"stuck,omitempty" jsonschema:"no puedes seguir sin ayuda"`
	textInput
}

// sight es lo que se vio en una consulta.
type sight struct {
	done    string   // se cumplió: qué pasó
	failed  string   // esperar no lo va a cumplir: por qué
	pending string   // qué falta
	detail  []string // el estado, con texto que pudieron escribir otros
	body    string   // un texto largo de otra persona
	log     string   // el final de un registro: va sin pasar por markdown
	page    string   // la dirección de lo que se mira, para sus enlaces
	pace    time.Duration
	since   string
	reason  string // por qué acabó (internal/espera), como «wait.reason» en jh
}

func registerWaitFor(srv *mcp.Server, s *session) {
	add(srv, "wait_for", "Esperar a que pase algo", "Espera dentro de la llamada (50 s como mucho) a lo que diga for. Contesta «Cumplido», «No se cumplirá» (y por qué) o «Todavía no»: entonces repite con los mismos datos y el since que dé. Al acabar, reason= dice por qué. Termina antes si una persona te manda un recado. Úsala en vez de preguntar en bucle.", true, s.waitFor)
}

func (s *session) waitFor(ctx context.Context, in waitForInput) (out string, err error) {
	look, pace, err := s.watcher(in)
	if err != nil {
		return "", err
	}
	if in.MaxSeconds < 0 {
		return "", errors.New("«max_seconds» va de 1 a 50")
	}
	if note := s.sayProgress(ctx, in.Project, in.Agent, in.Doing, in.Stuck); note != "" {
		defer func() {
			if err == nil {
				out = join(out, note)
			}
		}()
	}
	budget := waitMax
	if in.MaxSeconds > 0 && in.MaxSeconds < int(waitMax/time.Second) {
		budget = time.Duration(in.MaxSeconds) * time.Second
	}
	leave, free := waiting.enter(s.c.pr.Actor.ID)
	defer leave()
	if !free {
		budget = 0
	}

	// Si el cliente se va, la herramienta lo sabe por la petición HTTP aunque el SDK no cancele ctx.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if s.req != nil {
		stop := context.AfterFunc(s.req, cancel)
		defer stop()
	}
	// Las pausas, además, se cortan cuando el proceso se apaga.
	pauses, stopPauses := context.WithCancel(ctx)
	defer stopPauses()
	if s.d.Stopping != nil {
		stop := context.AfterFunc(s.d.Stopping, stopPauses)
		defer stop()
	}
	now, pause := s.d.clock, s.d.pause
	if now == nil {
		now = time.Now
	}
	if pause == nil {
		pause = sleepContext
	}

	until := now().Add(budget)
	last := sight{since: in.Since, pending: "lo que pediste"}
	fails, trouble := 0, ""
	// broken es el fallo del servidor cuando ninguna consulta de esta llamada salió bien: entonces no se sabe si falta algo, y
	// contestar «todavía no» haría esperar para siempre (con pausas largas no se llega a waitFailures en una llamada).
	seen := false
	var broken error
	archiveSeen := false // si el proyecto está archivado: una vez por llamada y solo si hay que esperar
	for {
		v, err := look(ctx)
		s.drop()
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		var retry time.Duration
		step, limited := pace, false
		if err != nil {
			var api *apiError
			if !errors.As(err, &api) {
				return "", err
			}
			switch {
			case api.Status == http.StatusTooManyRequests:
				limited, broken = true, nil
				trouble = "se gastó el cupo de peticiones: " + api.Message
			case api.Status >= 500 || api.Status == http.StatusRequestTimeout:
				if fails++; fails >= waitFailures {
					return "", err
				}
				trouble = "la última consulta falló: " + api.Message
				if !seen {
					broken = err
				}
			default:
				return "", fmt.Errorf("No se cumplirá esperando: %w", err)
			}
			retry = time.Duration(api.RetryAfter) * time.Second
			step = max(step, retry)
		} else {
			fails, trouble = 0, ""
			seen, broken = true, nil
			if v.done == "" && v.failed == "" && !archiveSeen {
				archiveSeen = true
				if s.archived(ctx, in) {
					r := espera.Archivado()
					v.failed, v.pending, v.reason = r.Imposible, "", r.Motivo
				}
			}
			if v.done != "" || v.failed != "" {
				return waitReport(ctx, in, v, ""), nil
			}
			last = v
			if v.pace > 0 {
				step = v.pace
			}
		}
		// Un recado cambia lo que había que hacer: la espera acaba y el recado va debajo (deliverErrands).
		if s.takeErrands(ctx) {
			return waitReport(ctx, in, last, join(trouble, "Llegó un recado, va debajo: atiéndelo y, si sigues esperando, vuelve a llamar.")), nil
		}
		left := until.Sub(now())
		if left <= 0 || pauses.Err() != nil {
			if broken != nil && pauses.Err() == nil {
				return "", neverSeen(broken)
			}
			var hint string
			switch {
			case pauses.Err() != nil:
				hint = "jighub se está reiniciando: vuelve a llamar en unos segundos."
			case limited:
				hint = fmt.Sprintf("No vuelvas a llamar antes de %d s.", seconds(max(retry, time.Second)))
			case !free:
				hint = fmt.Sprintf("Tienes demasiadas esperas a la vez (%d como mucho), así que esta miró una sola vez: no vuelvas antes de %d s.", waitsPerAccount, seconds(step))
			case step > time.Minute:
				hint = fmt.Sprintf("Basta con volver dentro de %d s.", seconds(step))
			}
			return waitReport(ctx, in, last, join(trouble, hint)), nil
		}
		// Si no da tiempo a otra consulta, se gasta lo que queda sin preguntar: así la llamada siguiente no sale antes de hora.
		nap, again := step, true
		if left < step {
			nap, again = left, false
		}
		if err := pause(pauses, nap); err != nil {
			if ctx.Err() != nil || pauses.Err() == nil {
				return "", err
			}
			return waitReport(ctx, in, last, join(trouble, "jighub se está reiniciando: vuelve a llamar en unos segundos.")), nil
		}
		// Lo que se entrega tras una pausa es lo que el token puede leer ahora, no al empezar.
		if err := s.stillValid(ctx); err != nil {
			return "", err
		}
		if !again {
			if broken != nil {
				return "", neverSeen(broken)
			}
			var hint string
			switch rest := step - nap; {
			case limited && retry > nap:
				hint = fmt.Sprintf("No vuelvas a llamar antes de %d s.", seconds(retry-nap))
			case step >= time.Minute && rest > 0:
				hint = fmt.Sprintf("Basta con volver dentro de %d s.", seconds(rest))
			}
			return waitReport(ctx, in, last, join(trouble, hint)), nil
		}
	}
}

func neverSeen(err error) error {
	return fmt.Errorf("No se pudo consultar, así que no se sabe si falta algo: %w\nVuelve a llamar con los mismos datos y el mismo since; si sigue fallando, no es cosa de esperar.", err)
}

// waitsNotArchived son las esperas de algo que en un proyecto archivado ya no puede pasar (como «jh esperar»).
var waitsNotArchived = []string{"review", "path", "queue", "plan", "issue", "discussion"}

// archived dice si el proyecto está archivado, cuando eso decide. No poder leerlo no corta la espera.
func (s *session) archived(ctx context.Context, in waitForInput) bool {
	base, err := projectPath(in.Project)
	if err != nil || !slices.Contains(waitsNotArchived, in.For) {
		return false
	}
	var x struct {
		Archived bool `json:"archived"`
	}
	return s.read(ctx, base+"/what-can-i-do", &x) == nil && x.Archived
}

// stillValid vuelve a validar el token de quien espera: revocado, vencido o con el agente en pausa, la espera acaba ahí. Los
// permisos sobre cada cosa los mira la API en cada lectura.
func (s *session) stillValid(ctx context.Context) error {
	raw := s.c.raw.reveal()
	if raw == "" || s.d.Authenticate == nil {
		return nil
	}
	_, err := s.d.Authenticate(ctx, raw, s.c.ip)
	switch {
	case errors.Is(err, tokens.ErrAgentPaused):
		return errors.New(tokens.PausedMessage)
	case errors.Is(err, tokens.ErrInvalidToken):
		return errors.New("el token ya no vale (venció o se revocó): la espera acaba aquí")
	case err != nil:
		return errors.New("no se pudo volver a validar el token: vuelve a llamar")
	}
	return nil
}

func seconds(d time.Duration) int { return int((d + time.Second - 1) / time.Second) }

func join(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(p string) bool { return p == "" }), "\n")
}

func sleepContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func waitReport(ctx context.Context, in waitForInput, v sight, note string) string {
	t := newText(ctx, in.textInput)
	switch {
	case v.done != "":
		t.line("Cumplido: %s", v.done)
	case v.failed != "":
		t.line("No se cumplirá: %s", v.failed)
	default:
		again := "con los mismos datos"
		if v.since != "" {
			again += " y since=" + v.since
		}
		t.line("Todavía no: falta %s. Vuelve a llamar a wait_for %s.", v.pending, again)
	}
	if v.reason != "" && (v.done != "" || v.failed != "") {
		t.line("reason=%s", v.reason)
	}
	if note != "" {
		t.line("%s", t.inline(note, 600))
	}
	if len(v.detail) > 0 || v.body != "" || v.log != "" {
		if v.page != "" {
			t.inProject(v.page)
		}
		t.open()
		for _, l := range v.detail {
			t.line("%s", t.inline(l, 500))
		}
		if v.body != "" {
			t.markdown(v.body, 4000)
		}
		if v.log != "" {
			t.code(v.log, waitLogShown+logview.MaxLine)
		}
		t.close()
	}
	return t.finish()
}

// read es una consulta de la espera: suelta al momento la memoria que la API apartó, que lo leído cabe en lo que se guarda.
func (s *session) read(ctx context.Context, path string, out any) error {
	defer s.drop()
	return s.get(ctx, path, out)
}

// waitList junta una lista entera: con una sola página no se puede decir que todo esté bien.
func waitList[T any](ctx context.Context, s *session, path string) ([]T, error) {
	return waitListWith[T](ctx, s, path, url.Values{})
}

// waitListWith es waitList con parámetros propios.
func waitListWith[T any](ctx context.Context, s *session, path string, q url.Values) ([]T, error) {
	q.Set("limit", "100")
	var all []T
	for range waitPages {
		var pg page[T]
		if err := s.read(ctx, path+"?"+q.Encode(), &pg); err != nil {
			return nil, err
		}
		if pg.Data == nil {
			return nil, errNotUnderstood
		}
		all = append(all, pg.Data...)
		if pg.Next == "" {
			return all, nil
		}
		q.Set("cursor", pg.Next)
	}
	return nil, fmt.Errorf("hay más de %d, que es lo que se mira de una vez: míralo en la web", waitPages*100)
}

var errNotUnderstood = errors.New("el servidor contestó algo que no se entiende")

type lookFunc func(context.Context) (sight, error)

// watcher comprueba los datos de cada caso y da cómo mirarlo y cada cuánto.
func (s *session) watcher(in waitForInput) (lookFunc, time.Duration, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return nil, 0, err
	}
	needs := func(ok bool, what string) error {
		if !ok {
			return fmt.Errorf("con for=%s hace falta «%s»", in.For, what)
		}
		return nil
	}
	switch in.For {
	case "proposal":
		if err := needs(in.Number > 0, "number"); err != nil {
			return nil, 0, err
		}
		look, err := s.watchProposal(base+"/proposals/"+strconv.Itoa(in.Number), in)
		return look, proposalPace, err
	case "backport":
		if err := needs(in.Number > 0, "number"); err != nil {
			return nil, 0, err
		}
		return s.watchBackport(base+"/proposals/"+strconv.Itoa(in.Number), strings.TrimSpace(in.Trunk)), waitPace, nil
	case "marker":
		look, err := s.watchMarker(base, in)
		return look, waitPace, err
	case "change", "review":
		if err := needs(in.Change > 0, "change"); err != nil {
			return nil, 0, err
		}
		path := base + "/changes/" + strconv.FormatUint(in.Change, 10)
		if in.For == "change" {
			return s.watchChecks(path + "/checks"), waitPace, nil
		}
		return s.watchReviews(path+"/reviews", in.FromPerson), waitPace, nil
	case "answer":
		path, err := questionPath(in.Project, in.ID)
		if err != nil {
			return nil, 0, err
		}
		return s.watchAnswer(path), waitPace, nil
	case "discussion":
		if err := needs(in.Number > 0, "number"); err != nil {
			return nil, 0, err
		}
		look, err := s.watchDiscussion(base+"/discussions/"+strconv.Itoa(in.Number), in)
		return look, waitPace, err
	case "deployment":
		id, err := segment(in.ID, "id")
		if err != nil {
			return nil, 0, err
		}
		return s.watchDeployment(base+"/deployments/"+id, in.Finished), waitPace, nil
	case "path":
		if err := needs(strings.Trim(in.Path, "/ ") != "", "path"); err != nil {
			return nil, 0, err
		}
		look, err := s.watchPath(base, in)
		return look, waitPace, err
	case "event":
		look, err := s.watchEvents(base+"/events", in)
		return look, waitPace, err
	case "green":
		return s.watchGreen(base, in), waitPace, nil
	case "held":
		id := strings.TrimSpace(in.ID)
		if err := needs(id != "", "id"); err != nil {
			return nil, 0, err
		}
		return s.watchHeld(base, id, in), waitPace, nil
	case "queue":
		look, err := s.watchQueue(base+"/queue", in.Since)
		return look, waitPace, err
	case "plan":
		if err := needs(in.Number > 0, "number"); err != nil {
			return nil, 0, err
		}
		look, err := s.watchPlan(base+"/issues/"+strconv.Itoa(in.Number)+"/plan", in.Since)
		return look, waitPace, err
	case "issue":
		if err := needs(in.Number > 0, "number"); err != nil {
			return nil, 0, err
		}
		if in.Comment {
			look, err := s.watchIssueComment(base+"/issues/"+strconv.Itoa(in.Number), in.Since)
			return look, waitPace, err
		}
		return s.watchIssue(base + "/issues/" + strconv.Itoa(in.Number)), waitPace, nil
	case "task":
		if _, err := uuid.Parse(in.ID); err != nil {
			return nil, 0, errors.New("con for=task, «id» es el de una ejecución, como lo da task_runs")
		}
		return s.watchTask(base+"/task-runs/"+in.ID, in.ID), waitPace, nil
	case "turn":
		return s.watchTurn(base+"/land-status", in.Project), turnPace, nil
	case "release", "export", "issue_export", "issue_archive", "issue_import":
		look, err := s.watchBackground(base, in)
		return look, waitPace, err
	}
	return nil, 0, errors.New("«for» es proposal, change, green, held, queue, plan, issue, review, answer, discussion, deployment, path, event, task, release, export, issue_export, issue_archive, issue_import, backport, marker o turn")
}

// waitLogShown es cuánto del final del registro va al acabar la espera de una tarea; lo demás, con task_runs.
const waitLogShown = 6000

func (s *session) watchTask(path, id string) lookFunc {
	return func(ctx context.Context) (sight, error) {
		var d struct {
			Run     taskRunOut `json:"run"`
			Log     string     `json:"log"`
			Waiting *struct {
				Reason string `json:"reason"`
			} `json:"waiting"`
		}
		if err := s.read(ctx, path, &d); err != nil {
			return sight{}, err
		}
		var v sight
		switch d.Run.State {
		case "":
			return sight{}, errNotUnderstood
		case "queued":
			v.pending = "que haya una máquina"
			if d.Waiting != nil {
				v.detail = append(v.detail, "No arranca: "+d.Waiting.Reason)
			}
			return v, nil
		case "running":
			v.pending = "que termine la tarea"
			return v, nil
		case "ok":
			v.done, v.reason = "la tarea salió bien.", espera.MotivoEjecucionBien
		default:
			v.reason = espera.MotivoEjecucionMal
			v.failed = "la tarea no salió bien (" + enClaraF(d.Run.State) + "). Busca el error con task_runs id=" + id + " search=error|FAIL|panic."
		}
		if d.Run.Detail != "" {
			v.detail = append(v.detail, d.Run.Detail)
		}
		v.log = logview.Select(ansi.Strip(d.Log), logview.Query{MaxLines: 40, MaxBytes: waitLogShown}).Plain()
		return v, nil
	}
}

func (s *session) watchChecks(path string) lookFunc {
	return func(ctx context.Context) (sight, error) {
		all, err := waitList[struct {
			Name    string `json:"name"`
			State   string `json:"state"`
			Summary string `json:"summary"`
			URL     string `json:"url"`
		}](ctx, s, path)
		if err != nil {
			return sight{}, err
		}
		var v sight
		failed, pending := 0, 0
		for _, k := range all {
			switch k.State {
			case "success":
			case "pending":
				pending++
			default: // failure, error
				failed++
			}
			v.detail = append(v.detail, dotted(enClaraF(k.State), k.Name, k.Summary, k.URL))
		}
		switch {
		case failed > 0:
			v.failed, v.reason = fmt.Sprintf("fallan %d comprobaciones.", failed), espera.MotivoFalla
		case len(all) == 0:
			v.pending = "que se publique alguna comprobación"
		case pending == 0:
			v.done, v.reason = "las comprobaciones pasaron.", espera.MotivoComprobado
		default:
			v.pending = fmt.Sprintf("que acaben %d comprobaciones", pending)
		}
		return v, nil
	}
}

// dotted une en una línea lo que no esté vacío.
func dotted(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(p string) bool { return p == "" }), " · ")
}

func (s *session) watchReviews(path string, fromPerson bool) lookFunc {
	return func(ctx context.Context) (sight, error) {
		all, err := waitList[struct {
			State       string `json:"state"`
			Reviewer    string `json:"reviewer"`
			Kind        string `json:"kind"`
			Body        string `json:"body"`
			Open        bool   `json:"open"`
			WithdrawnAt string `json:"withdrawn_at"`
		}](ctx, s, path)
		if err != nil {
			return sight{}, err
		}
		var v sight
		var concerns []string
		good := false
		for _, r := range all {
			if r.WithdrawnAt != "" {
				continue
			}
			switch {
			case r.State == "ok" && (r.Kind != "agent" || !fromPerson):
				good = true
			case r.State == "concern" && r.Open:
				concerns = append(concerns, "@"+r.Reviewer)
			}
			v.detail = append(v.detail, dotted(enClaraF(r.State), person{Handle: r.Reviewer, Kind: r.Kind}.String(), r.Body))
		}
		switch {
		case len(concerns) > 0:
			v.failed, v.reason = fmt.Sprintf("hay %d reparos abiertos.", len(concerns)), espera.MotivoReparos
		case good:
			v.done, v.reason = "hay un visto bueno y ningún reparo abierto.", espera.MotivoAprobado
		case fromPerson:
			v.pending = "el visto bueno de una persona"
		default:
			v.pending = "una revisión"
		}
		return v, nil
	}
}

func (s *session) watchAnswer(path string) lookFunc {
	return func(ctx context.Context) (sight, error) {
		var got questionOut
		if err := s.read(ctx, path, &got); err != nil {
			return sight{}, err
		}
		v := sight{pace: time.Duration(got.RetryAfter) * time.Second}
		switch got.State {
		case "":
			return sight{}, errNotUnderstood
		case "waiting":
			v.pending = "la respuesta de una persona"
		case "answered":
			v.reason = espera.MotivoRespondida
			v.done = "respondió una persona que ya no está."
			if got.AnsweredBy != "" {
				v.done = "respondió @" + got.AnsweredBy + " (persona)."
			}
			v.body = got.Answer
		case "withdrawn", "expired":
			v.reason = espera.MotivoSinRespuesta
			v.failed = "la pregunta se cerró sin respuesta (" + enClaraF(got.State) + ")."
			if got.State == "expired" && got.IfNoAnswer != "" {
				v.failed = "nadie contestó a tiempo: puedes seguir con lo que anunciaste. " + noApprovalNote
				if got.Answer != "" { // la corrección llegó después
					v.failed, v.done, v.body = "", "una persona corrigió lo que hiciste sin respuesta.", got.Answer
					v.reason = espera.MotivoRespondida
				}
			}
		default:
			v.failed, v.reason = "la pregunta se cerró sin respuesta.", espera.MotivoSinRespuesta
		}
		return v, nil
	}
}

func (s *session) watchDiscussion(path string, in waitForInput) (lookFunc, error) {
	before := -1
	if in.Since != "" {
		n, err := strconv.Atoi(strings.TrimPrefix(in.Since, "c"))
		if err != nil || n < 0 || !strings.HasPrefix(in.Since, "c") {
			return nil, errors.New("«since» es el que devolvió la llamada anterior, tal cual")
		}
		before = n
	}
	return func(ctx context.Context) (sight, error) {
		var x struct {
			Number   int    `json:"number"`
			Title    string `json:"title"`
			State    string `json:"state"`
			Answered *bool  `json:"answered"` // solo en preguntas
			Answer   string `json:"answer_comment_id"`
			Comments int    `json:"comments"`
			URL      string `json:"url"`
		}
		if err := s.read(ctx, path+"?limit=1", &x); err != nil {
			return sight{}, err
		}
		if x.Number == 0 {
			return sight{}, errNotUnderstood
		}
		if before < 0 {
			before = x.Comments
		}
		byComment := in.Comment || x.Answered == nil
		v := sight{since: "c" + strconv.Itoa(before), pending: "una respuesta aceptada", page: x.URL,
			detail: []string{fmt.Sprintf("#%d %s", x.Number, x.Title), x.URL}}
		if byComment {
			v.pending = "un comentario nuevo"
		}
		switch {
		case x.Answered != nil && *x.Answered:
			v.done, v.reason = "la pregunta tiene respuesta aceptada (comentario "+x.Answer+"): léela con get_discussion.", espera.MotivoRespondida
		case byComment && x.Comments > before:
			v.done, v.reason = fmt.Sprintf("hay %d comentarios nuevos: léelos con get_discussion.", x.Comments-before), espera.MotivoNovedades
		case x.State == "cerrada":
			v.failed, v.reason = fmt.Sprintf("la discusión #%d se cerró sin %s.", x.Number, v.pending), espera.MotivoCerrada
		}
		return v, nil
	}, nil
}

func (s *session) watchTurn(path, project string) lookFunc {
	return func(ctx context.Context) (sight, error) {
		var x struct {
			CanLand *bool `json:"can_land"`
			Reasons []struct {
				Reason string `json:"reason"`
			} `json:"reasons"`
			NoWait     bool `json:"waiting_wont_help"`
			TrunkRules []struct {
				Reason string `json:"reason"`
			} `json:"trunk_rules"`
		}
		if err := s.read(ctx, path, &x); err != nil {
			return sight{}, err
		}
		if x.CanLand == nil {
			return sight{}, errNotUnderstood
		}
		var v sight
		for _, r := range x.Reasons {
			v.detail = append(v.detail, r.Reason)
		}
		switch {
		case *x.CanLand:
			v.done, v.reason = "ahora puedes entrar cambios en "+project+".", espera.MotivoPuedeEntrar
			for _, r := range x.TrunkRules {
				v.detail = append(v.detail, "No en cualquier tronco: "+r.Reason)
			}
		case x.NoWait:
			v.failed, v.reason = "esperar no lo arregla.", espera.MotivoNoSeArregla
		default:
			v.pending = "poder entrar cambios"
		}
		return v, nil
	}
}

// waitBaseline es lo que había al empezar a esperar una propuesta: su versión, los comentarios y la hora de la última
// revisión.
type waitBaseline struct {
	version, comments int
	verdict           int64
}

func (b waitBaseline) String() string {
	return fmt.Sprintf("v%d.c%d.r%d", b.version, b.comments, b.verdict)
}

func parseBaseline(s string) (waitBaseline, error) {
	var b waitBaseline
	if s == "" {
		return b, nil
	}
	if _, err := fmt.Sscanf(s, "v%d.c%d.r%d", &b.version, &b.comments, &b.verdict); err != nil || b.version <= 0 || b.String() != s {
		return waitBaseline{}, errors.New("«since» es el que devolvió la llamada anterior, tal cual")
	}
	return b, nil
}

var verdictSays = map[string]string{"approve": "da el visto bueno", "request_changes": "pide cambios", "comment": "deja una revisión"}

func (s *session) watchProposal(path string, in waitForInput) (lookFunc, error) {
	base, err := parseBaseline(in.Since)
	if err != nil {
		return nil, err
	}
	switch in.Until {
	case "", "dependencies", "tests":
	default:
		return nil, errors.New("«until» es dependencies o tests; vacío espera a que se pueda unir")
	}
	since := in.Since
	return func(ctx context.Context) (sight, error) {
		var x struct {
			Number   int    `json:"number"`
			State    string `json:"state"`
			Version  int    `json:"version"`
			MergedTx uint64 `json:"merged_tx"`
			Comments int    `json:"comments"`
			URL      string `json:"url"`
			Checks   []struct {
				Name   string `json:"name"`
				State  string `json:"state"`
				Detail string `json:"detail"`
			} `json:"checks"`
			AwaitsRunApproval bool `json:"awaits_run_approval"`
			Chain             *struct {
				Failed string `json:"failed"`
			} `json:"chain"`
		}
		if err := s.read(ctx, path, &x); err != nil {
			return sight{}, err
		}
		if x.Number == 0 {
			return sight{}, errNotUnderstood
		}
		v := sight{since: since, page: x.URL}
		v.detail = []string{fmt.Sprintf("Propuesta #%d, versión %d.", x.Number, x.Version), x.URL}
		// Quien espera va a unir la versión que miró: una nueva no se da por comprobada en su nombre.
		if in.Until == "" && base.version != 0 && x.Version != base.version {
			v.failed = fmt.Sprintf("subieron la versión %d mientras esperabas: vuelve a mirar la propuesta y, si quieres, espera otra vez sin since.", x.Version)
			v.reason = espera.MotivoVersionNueva
			return v, nil
		}
		var failing int
		var pending []string
		for _, k := range x.Checks {
			switch k.State {
			case "fail":
				failing++
			case "pending":
				pending = append(pending, k.Name)
			}
			v.detail = append(v.detail, dotted(enClaraF(k.State), k.Name, k.Detail))
		}
		switch x.State {
		case "merged":
			v.done, v.reason = fmt.Sprintf("entró al tronco como @%d.", x.MergedTx), espera.MotivoUnida
			return v, nil
		case "closed":
			v.failed, v.reason = "la propuesta se cerró sin unir.", espera.MotivoCerrada
			return v, nil
		}
		if in.Until != "" {
			var r espera.Resultado
			var why string
			if in.Until == "tests" {
				r, why = espera.Pruebas(x.AwaitsRunApproval)
			} else {
				var d struct {
					DependsOn []espera.Dependencia `json:"depends_on"`
				}
				if err := s.read(ctx, path+"/dependencies", &d); err != nil {
					return sight{}, err
				}
				if d.DependsOn == nil {
					return sight{}, errNotUnderstood
				}
				r, why = espera.Dependencias(d.DependsOn)
			}
			v.done, v.failed, v.pending, v.since, v.reason = r.Hecho, r.Imposible, r.Falta, "", why
			return v, nil
		}

		var list struct {
			Items []struct {
				Key      string `json:"key"`
				State    string `json:"state"`
				Title    string `json:"title"`
				Action   string `json:"action"`
				Optional bool   `json:"optional"`
			} `json:"items"`
		}
		if err := s.read(ctx, path+"/missing", &list); err != nil {
			return sight{}, err
		}
		if len(list.Items) == 0 {
			return sight{}, errNotUnderstood
		}
		var reviews struct {
			Verdicts []struct {
				Reviewer person    `json:"reviewer"`
				Version  int       `json:"version"`
				Verdict  string    `json:"verdict"`
				Counts   bool      `json:"counts"`
				At       time.Time `json:"at"`
			} `json:"verdicts"`
		}
		if err := s.read(ctx, path+"/verdicts", &reviews); err != nil {
			return sight{}, err
		}

		first := base.version == 0
		if first {
			base = waitBaseline{version: x.Version, comments: x.Comments}
			for _, r := range reviews.Verdicts {
				base.verdict = max(base.verdict, r.At.UnixNano())
			}
			since = base.String()
			v.since = since
		}
		asks := 0
		var news []string
		for _, r := range reviews.Verdicts {
			arrived := !first && r.At.UnixNano() > base.verdict
			// Uno de una versión anterior que ya estaba al empezar no corta la espera: falta que vuelvan a opinar.
			if r.Verdict == "request_changes" && (arrived || r.Counts && r.Version == x.Version) {
				asks++
				v.detail = append(v.detail, "@"+r.Reviewer.Handle+" pide cambios")
			}
			if arrived {
				news = append(news, "@"+r.Reviewer.Handle+" "+verdictSays[r.Verdict])
			}
		}
		if n := x.Comments - base.comments; n > 0 {
			news = append(news, fmt.Sprintf("%d comentario(s) nuevo(s)", n))
		}
		v.detail = append(v.detail, news...)

		var missing, blocked, keys []string
		for _, n := range list.Items {
			// «merger» es quién la une: que la tenga que unir otra persona no impide que se pueda unir.
			if n.State == "done" || n.Optional || n.Key == "merger" {
				continue
			}
			missing = append(missing, n.Title)
			// Los cambios pedidos se miran arriba; un tronco congelado u horario se abre solo.
			if n.State == "blocked" && n.Key != "changes" && n.Key != "frozen" {
				blocked = append(blocked, strings.TrimSpace(n.Title+". "+n.Action))
				keys = append(keys, n.Key)
			}
			v.detail = append(v.detail, "Falta: "+n.Title)
		}
		switch {
		case asks > 0:
			v.failed, v.reason = "piden cambios.", espera.MotivoPidenCambios
			return v, nil
		case failing > 0:
			v.failed, v.reason = fmt.Sprintf("fallan %d comprobaciones.", failing), espera.MotivoFalla
			return v, nil
		case len(blocked) > 0:
			v.failed, v.reason = "está bloqueada.", espera.Bloqueo(keys)
			for _, b := range blocked {
				v.detail = append(v.detail, "Bloquea: "+b)
			}
			return v, nil
		}
		if in.Comment {
			v.pending = "un comentario o una revisión"
			if len(news) > 0 {
				v.done, v.reason = "llegaron novedades: míralas con get_review.", espera.MotivoNovedades
			}
			return v, nil
		}
		left := len(slices.Compact(append(pending, missing...)))
		switch {
		// Sin ninguna comprobación no hay nada en verde: el servidor no las pudo leer.
		case len(x.Checks) > 0 && left == 0:
			v.done, v.reason = "la propuesta se puede unir.", espera.MotivoLista
			if x.AwaitsRunApproval {
				v.done = "la propuesta se puede unir, aunque sus pruebas no se han aprobado ni corrido: unirla las aprueba."
			}
			return v, nil
		}
		if motivo, por := espera.SinAvance(espera.Abierta{Borrador: x.State == "draft", SinAprobar: x.AwaitsRunApproval,
			CadenaFallida: x.Chain != nil && x.Chain.Failed != "", Pendientes: pending, Faltan: len(missing)}); motivo != "" {
			if motivo == espera.MotivoPruebasSinAprobar {
				por += " Con until=tests la aguardas."
			}
			v.failed, v.reason = por, motivo
			return v, nil
		}
		switch {
		case len(news) > 0:
			v.failed, v.reason = "hay novedades: mira la propuesta con get_review y, si quieres, espera otra vez sin since.", espera.MotivoNovedades
		case left == 0:
			v.pending = "las comprobaciones"
		default:
			v.pending = fmt.Sprintf("lo que se dice abajo (%d cosas)", left)
		}
		return v, nil
	}, nil
}
