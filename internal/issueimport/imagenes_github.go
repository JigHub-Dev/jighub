package issueimport

// Las imágenes subidas a GitHub. Las de un repositorio público se bajan de su dirección. Las de uno privado solo se abren con
// la dirección firmada, de pocos minutos, que GitHub escribe en el HTML del texto (`Accept: …full+json`): se pide la del issue
// cuando la directa falla. Ninguna descarga lleva el token, solo se va a las máquinas de imágenes de GitHub y los saltos se
// siguen como los de un adjunto (adjuntos.go).

import (
	"context"
	"encoding/json"
	"errors"
	"html"
	"io"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

var (
	// ghUploadRE son las direcciones con las que GitHub escribe lo que se sube a un issue.
	ghUploadRE = regexp.MustCompile(`^https://(?:github\.com/user-attachments/assets/[0-9a-f-]{36}|github\.com/[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+/assets/[0-9]+/[0-9a-f-]{36}|user-images\.githubusercontent\.com/[0-9]+/[A-Za-z0-9_.-]+)$`)
	// ghFileRE son las de los adjuntos que no son imágenes («…/files/<número>/<nombre>»).
	ghFileRE   = regexp.MustCompile(`^https://github\.com/(?:user-attachments|[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)/files/[0-9]+/[^/?#]+$`)
	ghSignedRE = regexp.MustCompile(`https://private-user-images\.githubusercontent\.com/[^"'<>\s]+`)
	ghAssetRE  = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
)

func (g *GitHub) upload(link string) (string, bool) {
	if !ghUploadRE.MatchString(link) && !ghFileRE.MatchString(link) || strings.Contains(link, "/../") {
		return "", false
	}
	return link, true
}

func (g *GitHub) picturesOf(number int) { g.pictureIssue, g.pictureHTML, g.signed = number, nil, nil }

// PicturesFrom es PicturesOf para lo que no es un issue: pages da el HTML ya pintado de sus textos, donde GitHub pone las
// direcciones firmadas. Los demás orígenes no lo necesitan.
func PicturesFrom(client AssetClient, pages func(context.Context) ([]string, error)) {
	if g, ok := client.(*GitHub); ok {
		g.pictureIssue, g.pictureHTML, g.signed = 0, pages, nil
	}
}

func (g *GitHub) picture(ctx context.Context, link string, save func(io.Reader) error) error {
	err := g.warmed(ctx, link, save)
	if ghFileRE.MatchString(link) {
		// El token es de la API: estas direcciones son de la web y van sin él, así que las de un repositorio privado no se abren.
		if errors.Is(err, ErrAttachment) && g.Authenticated() {
			return attachmentErr("GitHub no lo entregó: los adjuntos de un repositorio privado solo se abren con sesión iniciada; descárgalo allí y súbelo aquí")
		}
		return err
	}
	asset := ghAssetRE.FindString(link)
	if !errors.Is(err, ErrAttachment) || asset == "" || !g.Authenticated() || g.pictureIssue <= 0 && g.pictureHTML == nil {
		return err
	}
	if g.signed == nil {
		signed, serr := g.signedPictures(ctx, g.pictureIssue)
		if serr != nil {
			return serr
		}
		g.signed = signed
	}
	if address := g.signed[asset]; address != "" {
		return g.download1(ctx, address, save)
	}
	return err
}

// download1 baja una imagen sin credencial. La dirección ya pasó por ghUploadRE o ghSignedRE.
func (g *GitHub) download1(ctx context.Context, address string, save func(io.Reader) error) error {
	l := leaseOf(ctx)
	l.drop()
	err := g.follow(ctx, address, save)
	if herr := l.hold(ctx); herr != nil && err == nil {
		return herr
	}
	return err
}

// follow es download1 sin soltar el turno: lo usan también las descargas por delante.
func (g *GitHub) follow(ctx context.Context, address string, save func(io.Reader) error) error {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.User != nil {
		return attachmentErr("la dirección de la imagen no se entiende")
	}
	for hop := 0; hop <= maxFileHops; hop++ {
		next, err := g.fileHop(ctx, u, false, "GitHub no la entregó", save)
		if next == nil {
			return err
		}
		u = next
	}
	return attachmentErr("demasiadas redirecciones")
}

// signedPictures son las direcciones firmadas de las imágenes del issue y sus comentarios, por el identificador de cada una.
func (g *GitHub) signedPictures(ctx context.Context, number int) (map[string]string, error) {
	ctx = context.WithValue(ctx, acceptKey{}, "application/vnd.github.full+json")
	out := map[string]string{}
	add := func(page string) {
		for _, found := range ghSignedRE.FindAllString(page, -1) {
			address := html.UnescapeString(found)
			u, err := url.Parse(address)
			if err != nil {
				continue
			}
			if asset := ghAssetRE.FindString(u.Path); asset != "" && len(out) < 1000 {
				out[asset] = address
			}
		}
	}
	if g.pictureHTML != nil {
		pages, err := g.pictureHTML(ctx)
		for _, page := range pages {
			add(page)
		}
		return out, err
	}
	type rendered struct {
		HTML string `json:"body_html"`
	}
	path := "/issues/" + strconv.Itoa(number)
	var issue rendered
	if err := g.GetJSON(ctx, path, nil, &issue); err != nil {
		return nil, err
	}
	add(issue.HTML)
	err := g.Items(ctx, path+"/comments", nil, func(raw json.RawMessage) error {
		var c rendered
		if err := json.Unmarshal(raw, &c); err != nil {
			return g.unreadable(err)
		}
		add(c.HTML)
		return nil
	})
	if errors.Is(err, ErrLimit) && !errors.Is(err, ErrBudget) { // con las que cupieron
		err = nil
	}
	return out, err
}
