package migrate

// Traer discusiones de un archivo: la carpeta `discusiones/` de la exportación de un proyecto (docs/diseno/exportar-proyecto.md),
// que es JSON abierto y la puede escribir cualquiera. Entran como las de una migración: el autor queda como texto, sin cuenta,
// y no hay avisos, menciones ni webhooks. Nada del zip se escribe en disco.

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/community"
	"jighub/internal/issueimport"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
	"jighub/internal/wiki"
)

// DiscussionZipMax es lo más que pesa el zip que se sube.
const DiscussionZipMax = 16 << 20

const (
	discZipRecords  = 12000    // entradas del índice
	discZipIndex    = 4 << 20  // lo que ocupa el índice
	discZipDoc      = 64 << 10 // un discusion.json
	discZipThread   = 4 << 20  // un comentarios.jsonl
	discZipTotal    = 96 << 20 // lo que suman descomprimidos
	discZipComments = 1000     // comentarios de una discusión
	discZipNamed    = 20       // discusiones que se nombran de las que no entraron, y de las que no entraron enteras

	// ProviderFile marca lo que no viene de un origen con nombre sino de un archivo subido.
	ProviderFile = "archivo"
)

// DiscussionZipResult es lo que pasó al traer el archivo.
type DiscussionZipResult struct {
	Created, Existing int
	Comments          int // comentarios y respuestas nuevos
	Hidden            int // ocultos o borrados en el origen: no vienen
	Skipped           []wiki.ImportSkipped
	More              int                  // las que no entraron y no se nombran
	Cut               []wiki.ImportSkipped // entraron, pero no enteras
	MoreCut           int                  // y las que no se nombran
}

func (r *DiscussionZipResult) skip(title, why string) {
	if len(r.Skipped) >= discZipNamed {
		r.More++
		return
	}
	r.Skipped = append(r.Skipped, wiki.ImportSkipped{Title: plainLine(title, maxDiscussionTitle), Why: why})
}

func (r *DiscussionZipResult) trimmed(title string, why []string) {
	switch {
	case len(why) == 0:
	case len(r.Cut) >= discZipNamed:
		r.MoreCut++
	default:
		r.Cut = append(r.Cut, wiki.ImportSkipped{Title: plainLine(title, maxDiscussionTitle), Why: strings.Join(why, "; ")})
	}
}

var discZipImports = tope.New(2, 1, 2*time.Second) // cada archivo se tiene entero en memoria

type zipDiscussion struct {
	Number    int       `json:"numero"`
	Title     string    `json:"titulo"`
	Category  string    `json:"categoria"`
	State     string    `json:"estado"`
	Author    string    `json:"autor"`
	Locked    bool      `json:"bloqueada"`
	Answer    string    `json:"respuesta"`
	Labels    []string  `json:"etiquetas"`
	CreatedAt time.Time `json:"creada"`
	Poll      []struct {
		Option string `json:"opcion"`
		Votes  int    `json:"votos"`
	} `json:"encuesta"`
}

type zipComment struct {
	ID        string    `json:"id"`
	Role      string    `json:"papel"`
	Thread    string    `json:"hilo"`
	Author    string    `json:"autor"`
	Body      string    `json:"texto"`
	CreatedAt time.Time `json:"creado"`
	Deleted   bool      `json:"borrado"`
	Hidden    bool      `json:"oculto"`
}

type zipCategory struct {
	Slug        string `json:"ruta"`
	Name        string `json:"nombre"`
	Description string `json:"descripcion"`
	Kind        string `json:"tipo"`
}

// zipThread es una discusión leída del archivo, lista para guardar.
type zipThread struct {
	d Discussion
	t DiscussionThread
}

type discussionArchive struct {
	files      map[string]*zip.File
	prefix     string // lo que va delante de «discusiones/»
	numbers    []int
	categories map[string]zipCategory
	read       int64 // lo descomprimido hasta ahora
}

func discussionZipRefused(why textos.EntregaAFrase) error {
	return zipErrorEntregaB(http.StatusUnprocessableEntity, func(ctx context.Context) string { return why(ctx) + " " + textos.EntregaBNoSeTrajoNada.T(ctx) })
}

// zipErrorEntregaB es un wiki.Error con la frase en los dos idiomas; Msg va en español, que es lo que recibe la API.
func zipErrorEntregaB(status int, f textos.EntregaAFrase) error {
	return textos.EntregaAConFrase(&wiki.Error{Status: status, Msg: f.ES()}, f)
}

// readDiscussionArchive abre y comprueba el zip y dice qué discusiones lleva.
func readDiscussionArchive(r io.ReaderAt, size int64) (*discussionArchive, error) {
	if size > DiscussionZipMax {
		return nil, zipErrorEntregaB(http.StatusRequestEntityTooLarge, func(ctx context.Context) string { return textos.EntregaBZipPasa.T(ctx, DiscussionZipMax>>20) })
	}
	if err := checkZipEndMax(r, size, discZipRecords, discZipIndex); err != nil {
		return nil, err
	}
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return nil, discussionZipRefused(textos.EntregaBNoEsZip.T)
	}
	a := &discussionArchive{files: map[string]*zip.File{}, categories: map[string]zipCategory{}}
	found := false
	for _, f := range zr.File {
		if !safeZipName(f.Name) {
			return nil, discussionZipRefused(textos.EntregaBZipRutaFuera.T)
		}
		if strings.HasSuffix(f.Name, "/") || hiddenZipName(f.Name) {
			continue
		}
		a.files[f.Name] = f
		prefix, n, ok := discussionEntry(f.Name)
		if !ok {
			continue
		}
		if found && prefix != a.prefix {
			return nil, discussionZipRefused(textos.EntregaBZipVariasCarpetas.T)
		}
		a.prefix, found = prefix, true
		a.numbers = append(a.numbers, n)
	}
	if !found {
		return nil, discussionZipRefused(textos.EntregaBZipSinDiscusiones.T)
	}
	if len(a.numbers) > maxDiscussions {
		return nil, discussionZipRefused(func(ctx context.Context) string { return textos.EntregaBZipDemasiadas.T(ctx, maxDiscussions) })
	}
	slices.Sort(a.numbers)
	a.numbers = slices.Compact(a.numbers)
	data, err := a.file("discusiones/categorias.json", discZipDoc)
	if errors.Is(err, errDiscussionEntryBig) {
		return nil, discussionZipRefused(textos.EntregaBCategoriasGrande.T)
	} else if err != nil {
		return nil, err
	}
	if data != nil {
		var list []zipCategory
		if json.Unmarshal(data, &list) != nil {
			return nil, discussionZipRefused(textos.EntregaBCategoriasMal.T)
		}
		for _, c := range list {
			a.categories[c.Slug] = c
		}
	}
	return a, nil
}

// discussionEntry reconoce «…/discusiones/N/discusion.json».
func discussionEntry(name string) (prefix string, number int, ok bool) {
	rest, ok := strings.CutSuffix(name, "/discusion.json")
	if !ok {
		return "", 0, false
	}
	at := strings.LastIndex(rest, "/")
	if at < 0 {
		return "", 0, false
	}
	n, err := strconv.Atoi(rest[at+1:])
	if err != nil || n < 1 || n > 1<<30 {
		return "", 0, false
	}
	prefix, ok = strings.CutSuffix(rest[:at], "discusiones")
	if !ok || prefix != "" && !strings.HasSuffix(prefix, "/") {
		return "", 0, false
	}
	return prefix, n, true
}

var errDiscussionEntryBig = errors.New("pasa del tope de tamaño") // idioma: no (lo recibe la API en el resultado)

// file lee una entrada; nil sin error si no está.
func (a *discussionArchive) file(name string, max int) ([]byte, error) {
	f := a.files[a.prefix+name]
	if f == nil {
		return nil, nil
	}
	data, err := readZipFile(f, max)
	if err != nil {
		return nil, discussionZipRefused(textos.EntregaBNoEsZip.T)
	}
	if a.read += int64(len(data)); a.read > discZipTotal {
		return nil, discussionZipRefused(textos.EntregaBZipOcupa.T)
	}
	if len(data) > max {
		return nil, errDiscussionEntryBig
	}
	return data, nil
}

// thread lee la discusión n y su conversación.
func (a *discussionArchive) thread(n int, now time.Time) (zipThread, error) {
	var out zipThread
	dir := "discusiones/" + strconv.Itoa(n) + "/"
	data, err := a.file(dir+"discusion.json", discZipDoc)
	if err != nil {
		return out, err
	}
	var doc zipDiscussion
	if json.Unmarshal(data, &doc) != nil || doc.Number != n {
		return out, errors.New("discusion.json no se puede leer o su número no es el de su carpeta") // idioma: no (lo recibe la API en el resultado)
	}
	past := func(t time.Time) time.Time {
		if t.IsZero() || t.After(now) || t.Year() < 1970 {
			return now
		}
		return t.UTC().Truncate(time.Microsecond)
	}
	cat := a.categories[doc.Category]
	if cat.Name == "" {
		cat.Name = doc.Category
	}
	d := Discussion{Number: n, Title: doc.Title, Author: doc.Author, Closed: doc.State == "cerrada", Locked: doc.Locked,
		Labels: doc.Labels, CreatedAt: past(doc.CreatedAt),
		Category: DiscussionCategory{Slug: doc.Category, Name: cat.Name, Description: cat.Description, Answerable: cat.Kind == community.CatQuestion, Kind: cat.Kind}}
	if len(d.Labels) > 20 {
		d.Labels = d.Labels[:20]
	}
	if len(doc.Poll) > 0 {
		p := &DiscussionPoll{Question: doc.Title}
		for _, o := range doc.Poll[:min(len(doc.Poll), 20)] {
			votes := min(max(o.Votes, 0), 1<<30)
			p.Votes += votes
			p.Options = append(p.Options, DiscussionPollOption{Text: o.Option, Votes: votes})
		}
		d.Poll = p
	}

	data, err = a.file(dir+"comentarios.jsonl", discZipThread)
	if err != nil {
		return out, err
	}
	var comments []zipComment
	dec := json.NewDecoder(bytes.NewReader(data))
	for {
		var c zipComment
		if err := dec.Decode(&c); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			if out.t.Cut { // lo que ya no se iba a traer no estropea lo demás
				break
			}
			return out, errors.New("comentarios.jsonl no se puede leer") // idioma: no (lo recibe la API en el resultado)
		}
		if c.Role == "description" {
			if !c.Hidden && !c.Deleted {
				d.Body = c.Body
			}
			continue
		}
		if c.Role != "comment" {
			continue
		}
		if len(comments) == discZipComments {
			out.t.Cut = true
			continue // la descripción puede venir después
		}
		comments = append(comments, c)
	}
	slices.SortStableFunc(comments, func(x, y zipComment) int { return x.CreatedAt.Compare(y.CreatedAt) })
	// Un solo nivel de hilos: la respuesta a una respuesta cuelga de la raíz.
	roots := map[string]string{}
	for _, c := range comments {
		if c.ID == "" || len(c.ID) > 100 || strings.ContainsRune(c.ID, 0) {
			continue
		}
		root := ""
		if c.Thread != "" {
			if r, ok := roots[c.Thread]; ok && r != "" {
				root = r
			} else {
				root = c.Thread
			}
		}
		roots[c.ID] = root
		if c.Hidden || c.Deleted {
			out.t.Hidden++
			continue
		}
		out.t.Comments = append(out.t.Comments, DiscussionComment{ID: c.ID, ReplyTo: root, Author: c.Author, Body: c.Body,
			Answer: c.ID == doc.Answer && root == "" && d.Category.Answerable, CreatedAt: past(c.CreatedAt)})
	}
	d.Comments = len(out.t.Comments)
	out.d = d
	return out, nil
}

// ImportDiscussionsZip trae a p las discusiones del zip de size bytes. by es quien lo pide. Quien llama ya comprobó que puede:
// mantener el proyecto. Devuelve lo hecho también cuando falla a medias; repetirlo no duplica.
func ImportDiscussionsZip(ctx context.Context, pool *pgxpool.Pool, p store.Project, by string, r io.ReaderAt, size int64) (DiscussionZipResult, error) {
	var res DiscussionZipResult
	if !p.DiscussionsOn || p.DiscussionsReadOnly {
		return res, zipErrorEntregaB(http.StatusConflict, textos.EntregaBZipApagadas.T)
	}
	release, ok := discZipImports.Acquire(ctx)
	if !ok {
		return res, wiki.ErrImportBusy
	}
	defer release()
	a, err := readDiscussionArchive(r, size)
	if err != nil {
		return res, err
	}
	q := store.New(pool)
	run := &runner{s: &Service{Pool: pool, Q: q}, proj: p, by: by, m: store.Migration{ID: uuid.New(), Provider: ProviderFile}}
	now := time.Now().UTC().Truncate(time.Microsecond)
	for _, n := range a.numbers {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		name := "#" + strconv.Itoa(n)
		th, err := a.thread(n, now)
		var refused *wiki.Error
		switch {
		case errors.As(err, &refused):
			return res, err
		case err != nil:
			res.skip(name, err.Error())
			continue
		}
		if t := strings.TrimSpace(th.d.Title); t != "" {
			name = t
		}
		// Sacada de este mismo proyecto: ya está, con el mismo número, fecha y título.
		have, err := q.GetDiscussion(ctx, store.GetDiscussionParams{ProjectID: p.ID, Number: int32(n)})
		if err != nil && !isNoRows(err) {
			return res, err
		}
		if err == nil && have.CreatedAt.Time.Equal(th.d.CreatedAt) && have.Title == discussionTitle(th.d) {
			res.Existing++
			continue
		}
		body, cutBody, err := run.discussionBody(ctx, th.d)
		if err != nil {
			res.skip(name, "su texto no se puede leer") // idioma: no (lo recibe la API en el resultado)
			continue
		}
		texts, cutTexts, err := run.discussionTexts(th.t.Comments)
		if err != nil {
			res.skip(name, "un comentario no se puede leer") // idioma: no (lo recibe la API en el resultado)
			continue
		}
		// La fecha de creación la distingue de la del mismo número de otro proyecto.
		run.m.Source = ProviderFile + ":" + strconv.FormatInt(th.d.CreatedAt.UnixMicro(), 10)
		// «public»: el archivo lo sube quien mantiene el proyecto y decide dónde se ve, como el zip de una wiki.
		got, err := run.writeDiscussion(ctx, th.d, th.t, "public", body, texts)
		switch {
		case errors.Is(err, errDiscussionsOff):
			return res, zipErrorEntregaB(http.StatusConflict, textos.EntregaBZipAMitad.T)
		case errors.Is(err, issueimport.ErrLimit):
			res.skip(name, "un proyecto admite hasta "+strconv.Itoa(maxDiscussions)+" discusiones") // idioma: no (lo recibe la API en el resultado)
			continue
		case err != nil:
			return res, err
		}
		if got.created {
			res.Created++
		} else {
			res.Existing++
		}
		res.Comments += got.added
		res.Hidden += th.t.Hidden
		var cut []string
		if cutBody {
			cut = append(cut, "el texto se recortó") // idioma: no (lo recibe la API en el resultado)
		}
		if cutTexts > 0 {
			cut = append(cut, "comentarios recortados por largos: "+strconv.Itoa(cutTexts)) // idioma: no (lo recibe la API en el resultado)
		}
		if th.t.Cut {
			cut = append(cut, "solo se trajeron los primeros "+strconv.Itoa(discZipComments)+" comentarios") // idioma: no (lo recibe la API en el resultado)
		}
		res.trimmed(name, cut)
	}
	return res, nil
}
