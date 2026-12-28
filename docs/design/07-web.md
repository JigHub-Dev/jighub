# 07. Web

The web is HTML rendered on the server with templ, made faster with htmx, plus Preact and plain JavaScript "islands" where a page needs real interaction. There is no single-page application.

Related: [06-flows](06-flows.md) (request chain, live updates), [09-security](09-security.md), [11-testing](11-testing.md).

## Where things are

| Piece | Path |
|---|---|
| HTTP handlers and routes | `internal/web/` |
| Screens (templ and view models) | `internal/web/vistas/`, one package per area |
| Interface texts, English and Spanish | `internal/textos/` |
| Choice of language, numbers and dates | `internal/idioma/` |
| Shared layout and components | `internal/web/ui/`, for example `internal/web/ui/shell.templ` |
| CSS, scripts, islands, fonts | `web/src/` |
| Front-end build | `web/build.mjs` |
| Serving compiled assets | `internal/web/static/static.go` |
| In-product help articles | `internal/web/ayuda/` |

Areas under `vistas`: `vadmin`, `vapi`, `vbase` (shared types), `vcodigo`, `vcomunidad`, `vcuentas`, `vrevision`, `vtrabajo`.

Code identifiers and comments are mostly Spanish, mixed with English.

## Narrow screens

The file page's side tree is hidden at `max-width: 900px`, so it is not sent there. `web/src/js/shell.js` stores which side of
that media query the window is on in the `jighub_pantalla` cookie (`estrecho` or `ancho`, nothing else). With `estrecho` the
panel arrives without entries and `web/src/islands/arbol.js` asks for them in one request when it is shown: the sheet is
opened, or the window becomes wide. Without the cookie (first visit, no JavaScript) the tree is in the HTML. Pages are
`no-store`, so no cached copy can serve the wrong width.

## Language

The interface is in English and Spanish. What decides, in order: the choice saved in the account, the one made in this browser
(a cookie), the browser's `Accept-Language`, and otherwise English. The selector posts to `/idioma`, and `<html lang>` carries
the result. A new account is saved with the language its sign-up was shown in, so that its e-mail and notifications use
it; accounts made from the server terminal or by SCIM start with no choice.

- Texts are Go values in `internal/textos`, one file per area, each declared with both languages. A missing one does not
  compile.
- Scripts and islands write both where they are used, with `tx` and `txn` from `web/src/js/idioma.js`.
- Domain errors shown to people carry both texts (`idioma.NuevoError`); show them with `idioma.Mensaje`.
- Numbers, dates and sizes are formatted by `internal/idioma`.
- What people write is not translated. The API, MCP, `jh` and exported files are in Spanish.

The conversion is not finished: some text is still only in Spanish. `python3 scripts/idiomas/faltan.py` counts it by area.

## Main pages

- **Home** (`/`, signed in). Whether things are going well and how much waits for you; what went wrong since you last marked it
  seen; what waits for you, answered or snoozed in its row; your open proposals; and one line per recent request. A visitor gets
  the gallery, or the landing page in `cloud` mode. Signed in, the gallery is reached with its query parameters (`/?orden=…`).
- **Notifications** (`/avisos`). What happened and asks nothing of you.
- **Request** (`/{org}/{proj}/pedido/{n}` for an issue, `/pedido-auto/{n}` for a conversation). What entered, who worked and
  what the agent left, with marking it as seen and undoing it: dry run, confirmation and progress.
- **Project home**. A row of documents (README, `docs/`, wiki pages) above the text. Each has its own address;
  `web/src/js/documentos.js` fetches only the panel.

## Rendering

A handler reads data, builds a view model and calls a templ component through `Server.render` (`internal/web/server.go`). `render` renders the whole component into a buffer before writing, so a panic in a template gives the error page and not half a page.

`ui.Shell` is the full document. Its `<body>` uses `hx-boost` with a morph swap (idiomorph): internal links and forms fetch a full page, which is merged into the current one. Focus and mounted islands survive navigation.

This has a consequence for security. htmx would treat any same-origin response as HTML. `htmxOnlyPages` (`internal/web/htmx_paginas.go`) lets an htmx request receive only jighub HTML pages; anything else becomes a normal navigation. `web/src/js/paginas.js` is the same rule in the browser. User-written content (`.prosa` containers) carries `hx-disable`.

Other behaviour that screens get for free:

- What a person typed is kept when a submit fails or the session expired (`keepTyped` in `internal/web/envio.go`, `web/src/js/envio.js`).
- A live refresh does not overwrite a half-written field (`web/src/js/vivo.js`).
- A form ends with a 303 redirect and a one-time notice (`Server.finish` in `internal/web/handlers_cuentas.go`).
- Error pages: `Server.fail`, `Server.notFound` (the same page for "does not exist" and "not allowed"), `Server.jigdFail`.

## Scripts and islands

`web/src/js/app.js` is the entry point that every page loads: htmx, morph, the shell and a few global behaviours. The rest is loaded on demand.

An island is an element:

```html
<div data-island="diff"></div>
```

- `web/src/js/shell.js` finds `[data-island]` elements, loads the module and its CSS, and calls its `montar(el)`. When the element leaves the page it calls `desmontar(el)`.
- The list of islands and their hashed URLs reaches the page in the `jighub-islas` meta tag (`static.Islands`).
- `data-perezosa` delays mounting until something asks for it.
- Island sources are in `web/src/islands/`. Some use Preact (`.jsx`: diff, palette, board); others are plain JavaScript. Some on-demand page scripts live in `web/src/js/` and are loaded the same way.
- `web/src/marco/` runs diagrams in an isolated frame.
- `vivo-sse` is the live island: one `EventSource` per tab and project; a signal makes the marked elements refetch their fragment with htmx. It backs off on errors and closes while the tab is hidden.

## The build

`web/build.mjs` uses esbuild. It writes hashed files, a manifest and precompressed copies into a `dist` folder inside `internal/web/static/`, which is embedded in the binary. In templates, link an asset by its logical name with `static.URL("app.css")`. Hashed files are cached as immutable; `static.Conservar` keeps the previous version's files for a while after an upgrade.

What matters is that pages feel fast; weight is one part of that. The build has a size target per kind of page, in gzip KB, set in `PRESUPUESTO`:

| Kind of page | JavaScript | CSS |
|---|---|---|
| normal | 50 | 60 |
| work pages (diff, editor, board) | 150 | 60 |

Going over the target only warns, naming the page, how far over it is and its heaviest file. The build fails at one and a half times the target (75 KB of JavaScript on a normal page), which is what a library added by mistake looks like. Do not split code just to get under the number: each extra file is another request the reader waits for. `PAGINAS` says which islands each page can load; `ALUSARLA` lists what loads only on use. An island in neither is measured as its own normal page.

## CSS before the first paint

`app.css` is one file, but a first visit does not wait for it. On a full page load without it in cache, `render` puts inside the HTML only the rules of `app.css` that can match that document (`internal/web/estilos`: a rule is left out when it needs a class or an id the document does not have), in the same order. The whole sheet follows as `<link media="print">`, which does not block painting; `web/src/js/estilos.js` switches it on when it arrives and sets the `jighub_css` cookie with its file name. From then on pages link it as usual, from cache. htmx responses and island mounting wait for the sheet, so nothing that arrives later is painted without it. Pages declare nothing: a new class only needs its rule. `TestCadaPaginaLlevaDentroElCSSQueUsa` caps the inline size per page and fails if a class in use is missing its rule. Script that adds elements at load time should wait for `estilosListos`, and the classes it puts on server content go in `deGuiones`, so their rules are inline and they stay styled when the sheet is slow or fails. In that case (failed, or more than 10 s) a boosted navigation is a full page load instead of a swap, so the new page brings its own rules.

## Rules a screen must follow

Enforced by code or tests:

| Rule | Why or where |
|---|---|
| Templates live under `internal/web/vistas/`, not directly in `internal/web` | `TestLasPlantillasVivenEnVistas` |
| No inline styles; inline scripts only with the request nonce (`templ.GetNonce(ctx)`) | The content security policy, `contentPolicy` in `internal/web/server.go` |
| `.prosa` containers carry `hx-disable` | `TestUserContentContainersDisableHTMX` |
| Interface text exists in English and Spanish | `TestTodoEstaEnLosDosIdiomas`, `TestElJSLlevaLosDosIdiomas` in `internal/textos` |
| One `h1`, landmarks, skip link, accessible names, unique ids, valid ARIA | `TestAccesibilidadDePaginas`, for the pages in its list |
| Every route lands in the router that will receive it | `TestTodaRutaLlegaASuMux` |
| Help articles only name routes that exist | `TestLaAyudaSoloNombraRutasQueExisten` |

By convention:

- Colors, type and spacing come from the tokens in `web/src/css/tokens.css`, light and dark. `node web/medir-contraste.mjs` checks contrast.
- The page works as HTML forms and links first; scripts add to it.
- Permissions are decided with `authz`, in the handler, never by hiding a button only.

## Adding a screen

1. **View.** In the right `vistas` package, write a view model and a templ component. Wrap it in the shared layout. Its texts
   go in `internal/textos`.
2. **Handler.** A method on `Server` in `internal/web/`.
3. **Wrapper.** Pick the one that fits:

   | Wrapper | Gives |
   |---|---|
   | `s.project(h)` | organization and project resolved, read permission checked |
   | `s.writer(action, h)` | inside `s.project`: a write that needs a permission, with a body limit |
   | `s.needUser(h)` | a signed-in user |
   | `s.acct(h)` | a signed-in user and its `accounts.Caller` |
   | `s.acct(s.fresh(h))` | also asks the person to confirm their identity again; the list of such routes is checked by `TestSoloSePideConfirmarDondeDiceLaLista` |

4. **Route.** Register it in `routes()` or in a `register...` function. Account and organization areas can append to `cuentasRoutes` from an `init`.
5. **Router.** Project paths go to the project router. A new first path segment that is not an organization goes in `reserved`, and, for `cloud` mode, in `rlsMaint`, `rlsNone` or `rlsPinned` (`internal/web/rls.go`). Without that it sees no data ([04-data-model](04-data-model.md)).
6. **Island, if needed.** Add the module in `web/src/islands/`, its entry in `web/build.mjs`, its page in `PAGINAS`, and the `data-island` element.
7. **Audit.** A new audited action needs a name in both languages: an entry in `auditTexts` or a call to `AuditText`
   (`internal/web/vistas/vbase/auditoria.go`).
8. **Tests.** Add the page to `paginasA11y` in `internal/web/a11y_test.go`.
9. **Other doors.** If agents should be able to do the same, add it to the API ([08-interfaces](08-interfaces.md)).

## Generation

Generated files are not versioned. Run this before building or testing:

```sh
bash scripts/generar.sh
```

| Step | Input | Output |
|---|---|---|
| `go` | `.templ` files; `internal/store/queries/` and `migrations/` | templ and sqlc Go code |
| `web` | `web/`, `package.json` | the `dist` assets and the math renderer copied into `internal/md/` |
| `sdk` | the API (`cmd/sdkgen`) | the SDKs in `sdk/`, which are versioned |

The script regenerates only what changed. It needs Go, and Node 24 or later. templ takes its version from `go.mod`; the sqlc version is set in the script.

A new install therefore fails to compile until you generate, and the binary stops at start if the front-end manifest is missing.
