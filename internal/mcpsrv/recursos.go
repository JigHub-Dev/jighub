package mcpsrv

// Recursos MCP: lo que la persona adjunta a la conversación desde su cliente (en Claude Code, con @). Cada lectura es la
// herramienta de lectura equivalente, así que pasa por las mismas rutas de /api/v1 (permisos, cupo y auditoría), con sus topes,
// sin binarios (salvo las imágenes de un archivo) y con el texto ajeno entre marcas. El filtro ?toolsets= no se les aplica: solo leen y no pesan en el contexto
// hasta que alguien los adjunta.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	resourceScheme = "jighub://"
	resourceMIME   = "text/plain"
)

// errNoResource es una dirección que no puede nombrar nada: se contesta como lo que no existe, sin llamar a la API.
var errNoResource = errors.New("no existe")

// fixedResources son los que salen en la lista: pocos y de la cuenta, porque lo de un proyecto depende de cuál.
var fixedResources = []struct {
	name, title, desc string
	read              func(s *session, ctx context.Context) (string, error)
}{
	{"mi-trabajo", "Mi trabajo", "Quién eres, tus issues abiertos, revisiones pedidas, avisos y proyectos (como my_work).",
		func(s *session, ctx context.Context) (string, error) { return s.myWork(ctx, myWorkInput{}) }},
	{"por-revisar", "Qué me toca revisar", "La cola de revisión de tu cuenta, lo que más urge primero (como review_queue).",
		func(s *session, ctx context.Context) (string, error) { return s.reviewQueue(ctx, reviewQueueInput{}) }},
}

// resourceKinds son las plantillas: jighub://{org}/{proyecto}/<kind>/<variable>.
var resourceKinds = []struct {
	kind, variable string
	title, desc    string
	// read devuelve el texto; lo que deje en img es el contenido del recurso, en vez del texto.
	read func(s *session, ctx context.Context, project, rest string, img *seenImages) (string, error)
}{
	{"archivo", "{+ruta}", "Archivo de un proyecto",
		"Un archivo en la punta del tronco; la ruta vale tal cual, con sus espacios y tildes, o codificada como en una URL (un % seguido de dos cifras hexadecimales se lee como codificado). Si es largo llega cortado (lo demás, con read_file), una imagen (PNG, JPEG, GIF o WebP, hasta 3 MB) llega como blob y de otro binario no va el contenido.",
		func(s *session, ctx context.Context, project, rest string, img *seenImages) (string, error) {
			if strings.Trim(rest, "/") == "" {
				return "", errNoResource
			}
			return s.readFileInto(ctx, readFileInput{Project: project, Path: rest}, img)
		}},
	{"issue", "{numero}", "Issue",
		"Un issue con su descripción y sus últimos comentarios (como get_issue).",
		func(s *session, ctx context.Context, project, rest string, _ *seenImages) (string, error) {
			n, err := resourceNumber(rest)
			if err != nil {
				return "", err
			}
			return s.getIssue(ctx, getIssueInput{issueRef: issueRef{Project: project, Number: int(n)}})
		}},
	{"propuesta", "{numero}", "Propuesta",
		"Una propuesta con sus archivos, veredictos y conversación, sin los diffs (como get_review).",
		func(s *session, ctx context.Context, project, rest string, _ *seenImages) (string, error) {
			n, err := resourceNumber(rest)
			if err != nil {
				return "", err
			}
			return s.getReview(ctx, reviewInput{Project: project, Proposal: int(n)})
		}},
	{"wiki", "{pagina}", "Página de la wiki",
		"Una página de la wiki por su dirección (como wiki_read).",
		func(s *session, ctx context.Context, project, rest string, _ *seenImages) (string, error) {
			if page := strings.TrimSpace(rest); page == "" || page == "." || page == ".." {
				return "", errNoResource
			}
			return s.wikiRead(ctx, wikiReadInput{Project: project, Page: rest})
		}},
	{"cambio", "{n}", "Cambio @N",
		"Un cambio entrado: motivo, notas, archivos, revisiones y conversación (como get_review).",
		func(s *session, ctx context.Context, project, rest string, _ *seenImages) (string, error) {
			n, err := resourceNumber(rest)
			if err != nil {
				return "", err
			}
			return s.getReview(ctx, reviewInput{Project: project, Change: n})
		}},
}

// resourceTemplate es la dirección con variables de una clase de recurso: la que se anuncia y la que nombra completion/complete.
func resourceTemplate(kind, variable string) string {
	return resourceScheme + "{org}/{proyecto}/" + kind + "/" + variable
}

// resourceNumber es el número de un issue, una propuesta o un cambio; cabe en un int en cualquier máquina.
func resourceNumber(v string) (uint64, error) {
	n, err := strconv.ParseUint(v, 10, 31)
	if err != nil || n == 0 {
		return 0, errNoResource
	}
	return n, nil
}

// uriLiteral es lo que las plantillas del SDK casan sin codificar, además de letras y cifras (RFC 3986).
const uriLiteral = "-._~:/?#[]@!$&'()*+,;="

// encodeResourceURI codifica lo que una plantilla no casa (espacios, tildes…); lo que ya viene codificado se queda como está.
func encodeResourceURI(uri string) string {
	hexa := func(c byte) bool { return strings.IndexByte("0123456789abcdefABCDEF", c) >= 0 }
	var b strings.Builder
	for i := 0; i < len(uri); i++ {
		c := uri[i]
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9', strings.IndexByte(uriLiteral, c) >= 0,
			c == '%' && i+2 < len(uri) && hexa(uri[i+1]) && hexa(uri[i+2]):
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// rawResourceURIs deja leer un recurso con la ruta escrita tal cual (es como la sugiere completion/complete): el SDK solo casa
// la codificada, así que se codifica antes de buscar la plantilla y la respuesta lleva la dirección que se pidió.
func rawResourceURIs(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		p, ok := req.GetParams().(*mcp.ReadResourceParams)
		if !ok || p == nil || !strings.HasPrefix(p.URI, resourceScheme) {
			return next(ctx, method, req)
		}
		asked := p.URI
		p.URI = encodeResourceURI(asked)
		res, err := next(ctx, method, req)
		if r, ok := res.(*mcp.ReadResourceResult); ok && r != nil {
			for _, c := range r.Contents {
				if c.URI == p.URI {
					c.URI = asked
				}
			}
		}
		return res, err
	}
}

// resourceParts parte jighub://org/proyecto/kind/resto. Cada parte llega codificada y sale descodificada.
func resourceParts(uri, kind string) (project, rest string, ok bool) {
	tail, found := strings.CutPrefix(uri, resourceScheme)
	parts := strings.SplitN(tail, "/", 4)
	if !found || len(parts) != 4 || parts[2] != kind {
		return "", "", false
	}
	for i, p := range parts {
		v, err := url.PathUnescape(p)
		if err != nil {
			return "", "", false
		}
		parts[i] = v
	}
	project = parts[0] + "/" + parts[1]
	if _, err := projectPath(project); err != nil {
		return "", "", false
	}
	return project, parts[3], true
}

// resourceResult entrega lo leído. Un 404 de la API (no existe o no se ve: son lo mismo) sale como recurso no encontrado.
func resourceResult(uri, out string, err error) (*mcp.ReadResourceResult, error) {
	var refused *apiError
	if errors.Is(err, errNoResource) || errors.As(err, &refused) && refused.Status == http.StatusNotFound {
		return nil, mcp.ResourceNotFoundError(uri)
	}
	if err != nil {
		return nil, err
	}
	out = cutResponse(out, 0, func(int) string { return "El resto, con la herramienta de lectura equivalente, que lo da por partes" })
	return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: uri, MIMEType: resourceMIME, Text: out}}}, nil
}

func registerResources(srv *mcp.Server, s *session) {
	srv.AddReceivingMiddleware(rawResourceURIs)
	for _, r := range fixedResources {
		srv.AddResource(&mcp.Resource{URI: resourceScheme + r.name, Name: r.name, Title: r.title, Description: r.desc, MIMEType: resourceMIME},
			func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
				out, err := r.read(s, ctx)
				return resourceResult(req.Params.URI, out, err)
			})
	}
	for _, k := range resourceKinds {
		mime := resourceMIME
		if k.kind == "archivo" {
			mime = "" // puede ser una imagen: el tipo lo dice cada lectura
		}
		srv.AddResourceTemplate(&mcp.ResourceTemplate{URITemplate: resourceTemplate(k.kind, k.variable),
			Name: k.kind, Title: k.title, Description: k.desc, MIMEType: mime},
			func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
				uri := req.Params.URI
				project, rest, ok := resourceParts(uri, k.kind)
				if !ok {
					return resourceResult(uri, "", errNoResource)
				}
				var img seenImages
				out, err := k.read(s, ctx, project, rest, &img)
				if err == nil && len(img.list) > 0 {
					return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: uri, MIMEType: img.list[0].MIMEType, Blob: img.list[0].Data}}}, nil
				}
				return resourceResult(uri, out, err)
			})
	}
}
