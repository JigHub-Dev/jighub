# 07. Web

The web is HTML rendered on the server with templ, made faster with htmx, plus Preact and plain JavaScript "islands" where a page needs real interaction. There is no single-page application.

Related: [06-flows](06-flows.md) (request chain, live updates), [09-security](09-security.md), [11-testing](11-testing.md).

## Where things are

| Piece | Path |
|---|---|
| HTTP handlers and routes | `internal/web/` |
| Screens (templ and view models) | `internal/web/vistas/`, one package per area |
| Shared layout and components | `internal/web/ui/`, for example `internal/web/ui/shell.templ` |
| CSS, scripts, islands, fonts | `web/src/` |
| Front-end build | `web/build.mjs` |
| Serving compiled assets | `internal/web/static/static.go` |
| In-product help articles | `internal/web/ayuda/` |

Areas under `vistas`: `vadmin`, `vapi`, `vbase` (shared types), `vcodigo`, `vcomunidad`, `vcuentas`, `vrevision`, `vtrabajo`.

The interface text is in Spanish (`lang="es"`). Code identifiers and comments are mostly Spanish too, mixed with English.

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

The build has a size budget per kind of page, in gzip KB, set in `PRESUPUESTO`:

| Kind of page | JavaScript | CSS |
|---|---|---|
| normal | 50 | 60 |
| work pages (diff, editor, board) | 150 | 60 |

The build fails when a page goes over. `PAGINAS` says which islands each page can load; `ALUSARLA` lists what loads only on use. An island in neither is measured as its own normal page.

## Rules a screen must follow

Enforced by code or tests:

| Rule | Why or where |
|---|---|
| Templates live under `internal/web/vistas/`, not directly in `internal/web` | `TestLasPlantillasVivenEnVistas` |
| No inline styles; inline scripts only with the request nonce (`templ.GetNonce(ctx)`) | The content security policy, `contentPolicy` in `internal/web/server.go` |
| `.prosa` containers carry `hx-disable` | `TestUserContentContainersDisableHTMX` |
| One `h1`, landmarks, skip link, accessible names, unique ids, valid ARIA | `TestAccesibilidadDePaginas`, for the pages in its list |
| Every route lands in the router that will receive it | `TestTodaRutaLlegaASuMux` |
| Help articles only name routes that exist | `TestLaAyudaSoloNombraRutasQueExisten` |

By convention:

- Colors, type and spacing come from the tokens in `web/src/css/tokens.css`, light and dark. `node web/medir-contraste.mjs` checks contrast.
- The page works as HTML forms and links first; scripts add to it.
- Permissions are decided with `authz`, in the handler, never by hiding a button only.

## Adding a screen

1. **View.** In the right `vistas` package, write a view model and a templ component. Wrap it in the shared layout.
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
7. **Audit.** A new audited action needs a label in `AuditLabels` (`internal/web/vistas/vbase/auditoria.go`).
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
