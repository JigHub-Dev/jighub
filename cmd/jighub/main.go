// Comando jighub: la plataforma web de proyectos de jig, en un solo binario.
//
//	jighub                 sirve la web (migra la base al arrancar)
//	jighub admin crear-dueno <usuario> [nombre]   crea al dueño sin abrir /registro y emite su enlace de entrada
//	jighub admin codigo-registro   la dirección, con su código, donde se crea la primera cuenta
//	jighub admin empezar-de-cero --confirmar   deja arrancar con la base vacía sobre una carpeta de datos que ya tuvo cuentas
//	jighub admin clave-perdida --confirmar   la clave de cifrado se perdió para siempre: seguir con la que está puesta
//	jighub admin reparar-dueno [usuario]   mete en la organización a quien administra la instalación y no figura en ella
//	jighub admin enlace [usuario]   emite un enlace de recuperación de un solo uso (sin usuario, para el dueño)
//	jighub admin dos-pasos-quitar <usuario>   quita la verificación en dos pasos de una cuenta que perdió el teléfono y los códigos
//	jighub admin migraciones-pendientes   qué le falta a la base para este binario y si obliga a cortar (sale con 0 o 3)
//	jighub admin migrar   aplica lo que falta antes de arrancar la versión nueva, sin el plazo de arranque
//	jighub admin cuotas [<organización> …]   las cuotas de cada organización y sus excepciones (modo cloud)
//	jighub admin lecturas encender|apagar   «Clonar sin cuenta», como el botón de /admin
//	jighub healthcheck     pregunta a /salud del propio proceso (para HEALTHCHECK del contenedor; sale con 1 si no responde)
//	jighub git-runner      atiende una orden de git por el socket de la entrada estándar (lo arranca systemd como otro usuario)
//	jighub git-probar      comprueba desde dentro de ese servicio que no llega a lo que no debe
//	jighub pintar          interno: pinta texto ajeno para «serve», sin base, red ni secretos
//	jighub version
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/anfitrion"
	"jighub/internal/arranque"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/candado"
	"jighub/internal/codesearch"
	"jighub/internal/comprobar"
	"jighub/internal/config"
	"jighub/internal/cuentas"
	"jighub/internal/db"
	"jighub/internal/deps/osv"
	"jighub/internal/gitsandbox"
	"jighub/internal/integridad"
	"jighub/internal/jigd"
	"jighub/internal/jigdauth"
	"jighub/internal/jobs"
	"jighub/internal/live"
	"jighub/internal/netguard"
	"jighub/internal/notify"
	"jighub/internal/obs"
	"jighub/internal/onboarding"
	"jighub/internal/pintor"
	"jighub/internal/proposals"
	"jighub/internal/purgados"
	"jighub/internal/rls"
	"jighub/internal/secretbox"
	"jighub/internal/sobrecarga"
	"jighub/internal/store"
	"jighub/internal/symbols"
	"jighub/internal/timbre"
	"jighub/internal/tokens"
	"jighub/internal/tope"
	"jighub/internal/web"
)

// version se fija al compilar con -ldflags "-X main.version=...".
var version = "dev"

func main() {
	if err := run(os.Args[1:]); err != nil {
		var s salida
		if errors.As(err, &s) { // la orden ya explicó qué pasa; solo queda el código de salida
			os.Exit(int(s))
		}
		fmt.Fprintln(os.Stderr, "jighub:", db.Explain(err))
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "version", "--version":
			fmt.Println("jighub", version)
			return nil
		case "admin":
			return admin(args[1:])
		case "healthcheck":
			return healthcheck()
		case "pintar": // interno: lo lanza «serve» para pintar texto ajeno; no lee configuración ni abre nada
			return pintor.Serve(os.Stdin, os.Stdout)
		case "git-runner":
			return gitRunner()
		case "git-probar":
			return gitsandbox.Probe(context.Background(), os.Getenv("JIGHUB_GIT_SOCKET"), os.Stdout)
		case "serve":
		default:
			return fmt.Errorf("comando desconocido %q: usa serve, admin, healthcheck o version", args[0])
		}
	}
	return serve()
}

// memoriaMinima es el menor límite de memoria admitido para `jighub serve` (docs/DESPLIEGUE.md).
const memoriaMinima = tope.MinLimit

// avisarPocaMemoria avisa si el límite del cgroup no llega al mínimo; 0 es sin límite o fuera de Linux. No impide arrancar.
func avisarPocaMemoria(limite int64) {
	if limite <= 0 || limite >= memoriaMinima {
		return
	}
	slog.Warn("jighub tiene menos memoria que el mínimo admitido y puede quedarse sin ella con trabajo grande; sube el límite del servicio (MemoryMax en systemd, mem_limit en compose)",
		"limite_mb", limite>>20, "minimo_mb", memoriaMinima>>20)
}

// avisarDesconocidas avisa de las variables JIGHUB_ que nada lee: con el nombre mal escrito se usaría el valor por omisión
// sin decir nada. No impide arrancar y no escribe valores.
func avisarDesconocidas(entorno []string) {
	for _, d := range config.Desconocidas(entorno) {
		datos := []any{"variable", d.Nombre}
		if d.Parecida != "" {
			datos = append(datos, "querías", d.Parecida)
		}
		slog.Warn("hay una variable de entorno que nada lee: corrige su nombre o quítala", datos...)
	}
}

func serve() error {
	cfg, err := config.FromEnv()
	slog.SetDefault(obs.NewLogger(obs.LogFormat(), os.Stderr))
	avisarDesconocidas(os.Environ()) // antes del error: el nombre mal escrito puede ser su causa
	if err != nil {
		return err
	}
	if err := cfg.ExigeJigd(); err != nil {
		return err
	}
	if err := secretbox.DeclararAnterior(cfg.SecretKey, cfg.SecretKeyAnterior); err != nil {
		return err
	}
	avisarPocaMemoria(tope.Limit())
	codesearch.SetRegexOff(!cfg.Regex)
	codesearch.SetSecond(cfg.CodeSearch)
	netguard.SetPublicURL(cfg.BaseURL) // lo que resuelva es este servidor: nadie de fuera lo alcanza desde dentro
	web.Version = version
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := connectDB(ctx, cfg, db.KeepWarm())
	if err != nil {
		return err
	}
	defer cerrarPool(pool)
	if cfg.Mode == config.ModeCloud { // antes de migrar: las tablas tienen que nacer del rol de la aplicación, no de un superusuario
		if err := rls.VerifyRole(ctx, pool); err != nil {
			return err
		}
	}
	// Antes de escribir nada: la base y la clave tienen que ser las de esta instalación (internal/arranque).
	if err := arranque.Comprobar(rls.Maintenance(ctx, "comprobaciones al arrancar"), pool, ajustesDeArranque(cfg, false)); err != nil {
		return err
	}
	if err := db.Migrate(ctx, pool, pasosDeMigracion(cfg)...); err != nil {
		return err
	}
	// El anuncio de «hay un proceso atendiendo» dura hasta que termina el drenado, no hasta la señal.
	vida, fin := context.WithCancel(context.WithoutCancel(ctx))
	defer fin()
	if err := db.EnMarcha(vida, pool); err != nil {
		return err
	}
	if cfg.Mode == config.ModeCloud {
		if err := db.VerifyCloud(ctx, pool); err != nil {
			return err
		}
	}
	// Lo que corre sin una petición detrás (arranque, mantenimiento, vigilante de jigd) cruza organizaciones por
	// naturaleza: va con contexto de mantenimiento explícito. La cola da a cada trabajo su alcance (jobs/alcance.go) (docs/CUENTAS-Y-PERMISOS.md «RLS en todas
	// las rutas»). Las peticiones HTTP no parten de este contexto: cada una trae el suyo (web/rls.go).
	ctx = rls.Maintenance(ctx, "arranque y tareas de fondo")
	// jigd por el socket Unix (por defecto) o por HTTPS con tokens que emite jighub (JIGHUB_JIGD_URL).
	jd := jigd.New(cfg.JigdSocket)
	q := store.New(db.Joined{Pool: pool})
	// Con una IP no hay passkeys: sin proveedor ni SSO nadie podría entrar, así que no se arranca.
	if auth.IPAddress(cfg.BaseURL) {
		if err := auth.CheckWayIn(ctx, q, cfg.BaseURL, cfg.GitHub.Enabled(), cfg.Google.Enabled(), cfg.Mode == config.ModeCloud); err != nil {
			return err
		}
		slog.Warn(auth.AvisoSinPasskeys, "url", cfg.BaseURL)
	}
	var issuer *jigdauth.Issuer
	if cfg.JigdURL != "" {
		issuer = &jigdauth.Issuer{Iss: cfg.BaseURL, Aud: cfg.JigdAudiences[0], Accounts: q, Authz: authz.New(q)}
		jd, err = jigd.NewNet(jigd.NetConfig{URL: cfg.JigdURL, PublicURL: cfg.JigdPublicURL, CAFile: cfg.JigdCAFile, Auth: issuer})
		if err != nil {
			return err
		}
		slog.Info("jigd por red", "url", cfg.JigdURL, "aud", cfg.JigdAudiences[0])
	}
	jd.WaitFor(jigd.DefaultWait) // un reinicio de jigd se espera en vez de enseñarse como error
	codesearch.SetMaxIndexing(cfg.MaxIndexing)
	sobrecarga.Code.Configure(sobrecarga.Config{Jobs: cfg.CodeJobs, PerAccount: cfg.CodeJobsPerAccount,
		Timeout: time.Duration(cfg.CodeJobSeconds) * time.Second})
	codesearch.SetMaxProjectBytes(cfg.SearchIndexMB << 20)
	symbols.SetLimits(0, cfg.SymbolsMaxMB<<20)
	codesearch.SetMaxTotalBytes(cfg.SearchIndexTotalMB << 20)
	codesearch.SetVisitors(time.Duration(cfg.SearchVisitorSeconds)*time.Second, time.Duration(cfg.SearchVisitorWaitSeconds)*time.Second,
		cfg.SearchVisitorQueue)
	if err := tope.SetSpool(cfg.SpoolDir, authz.DiskFull); err != nil {
		return fmt.Errorf("no se puede usar la carpeta de recepción %s (JIGHUB_SPOOL_DIR; sin ella, «recepcion» dentro de JIGHUB_DATA_DIR): "+ // idioma: no
			"da permiso de escritura al usuario con el que corre jighub o pon otra carpeta. Detalle: %w", cfg.SpoolDir, err) // idioma: no
	}
	if cfg.HeavyMemory > 0 && cfg.HeavyMemory < tope.MinTotal { // con menos, unir una propuesta grande diría siempre que no cabe
		slog.Warn("JIGHUB_HEAVY_MEMORY_MB es menos de lo que pide la operación más grande; se usa el mínimo", "pedido_mb", cfg.HeavyMemory>>20, "usado_mb", tope.MinTotal>>20)
		cfg.HeavyMemory = tope.MinTotal
	}
	tope.Heavy.SetTotal(cfg.HeavyMemory) // memoria de los trabajos pesados (internal/tope/memoria.go)
	if cfg.HeavyMemory == 0 {            // dicho a mano, se respeta
		tope.Heavy.SetAside(pintor.Reserved())
	}
	// Después del reparto: los topes de las propuestas no pasan de lo que cabe en él.
	asked := proposals.Limits{Files: cfg.ProposalMaxFiles, FileBytes: int(cfg.ProposalMaxFileKB << 10), Total: int(cfg.ProposalMaxMB << 20)}
	if got := proposals.SetLimits(asked, tope.Heavy.Max()); got.Files < asked.Files || got.FileBytes < asked.FileBytes || got.Total < asked.Total {
		slog.Warn("los topes de las propuestas quedan por debajo de lo pedido: máximo duro o memoria (JIGHUB_HEAVY_MEMORY_MB)",
			"archivos", got.Files, "bytes_por_archivo", got.FileBytes, "bytes_en_total", got.Total)
	}

	srv, err := web.New(ctx, cfg, pool, jd)
	if err != nil {
		return err
	}
	// Desde aquí el texto ajeno se pinta en procesos aparte con la memoria y el procesador limitados. Lo que se pintó antes
	// (la ayuda que viene en el binario) es nuestro.
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("pintor: no se sabe qué binario es este: %w", err)
	}
	pintores := pintor.Start(exe, "pintar")
	pintor.Install(pintores)
	defer pintores.Close()
	if issuer != nil {
		issuer.SetKeys(srv.Keyring())
	}
	// Lo eliminado para siempre no vuelve con un respaldo anterior: antes de atender nada y de arrancar la cola.
	if err := srv.ReapplyPurged(ctx); err != nil {
		return err
	}
	srv.Bootstrap(ctx)
	// Con dos procesos sobre la misma base (una actualización) solo uno hace el trabajo de fondo que no se puede repetir.
	lider := candado.NuevoLider(pool, "jighub:fondo")
	bell := timbre.Nuevo(pool)
	lider.AlTomar(func() { bell.Tocar(timbre.Cierres) })
	lider.Intentar(ctx)
	go bell.Run(ctx)
	go devolverMemoria(ctx)
	go lider.Correr(ctx)
	srv.SetLeader(lider.Es)
	srv.SetTimbre(bell)
	go srv.WarmSearch(ctx)
	go srv.RebuildPendingReleases(ctx) // los archivos de versión que quedaron pendientes, de uno en uno

	// Notificaciones por excepción y capa en vivo: el Watcher sondea jigd, el Hub reparte avisos y el Bus avisa a la web.
	hub := notify.New(q, notify.AuthzDirectory{Q: q, A: authz.New(q)}, nil)
	bus := live.NewBus()
	master, err := secretbox.LoadMasterKey(cfg.SecretKey, cfg.DataDir)
	if err != nil {
		return err
	}
	mailCfg := notify.MailFromEnv(cfg.BaseURL)
	mailCfg.DailyLimit, mailCfg.Reserve = cfg.MailDailyLimit, cfg.MailReserve
	mailCfg.Window, mailCfg.UnsubKey = time.Duration(cfg.MailGroupMinutes)*time.Minute, srv.UnsubscribeKey()
	mailCfg.PerHour = notify.NoticesPerHour
	mailer := &notify.Mailer{Q: q, Cfg: mailCfg, Transport: mailCfg.SMTPSender(), Subject: srv.MailSubject, Resummarize: srv.RebuildSummary}
	srv.SetUnsubscribe(mailCfg.UnsubKey)
	watcher := &live.Watcher{Q: q, JD: jd, Hub: hub, Bus: bus, OrgSlug: cfg.OrgSlug, Fast: cfg.PollEvery, Lider: lider.Es, Version: version}
	srv.SetVivo(hub, bus, watcher)
	srv.Space().Mail = mailer
	srv.Space().Incremental = true
	watcher.OnUpload = srv.Space().Uploading
	go srv.Space().Watch(ctx, lider.Es, watcher.TellsUploads) // las subidas de historia van directas a jigd (internal/espacio/en_marcha.go)
	srv.SetMail(mailCfg.Enabled())
	if mailCfg.Enabled() {
		srv.SetAccessMail(mailer)
	}
	if !mailCfg.Enabled() {
		slog.Info("correo de avisos apagado: sin JIGHUB_SMTP_ADDR y JIGHUB_SMTP_FROM los avisos solo van a la web")
	}

	// Crear proyectos, borrarlos y enviar su tronco a un repositorio externo (docs/PROYECTOS.md).
	imports, err := onboarding.New(pool, jd, authz.New(q), master, onboarding.Settings{WorkDir: cfg.ImportDir, MaxMB: cfg.ImportMaxMB,
		AllowHTTP: cfg.ImportAllowHTTP, AllowPrivate: cfg.ImportAllowPrivate, Cloud: cfg.Mode == config.ModeCloud, SSHDir: filepath.Join(cfg.DataDir, "ssh"),
		GitSocket: cfg.GitSocket, PushMirrorOff: !cfg.GitPushMirror,
		PushAllowPrivate: cfg.WebhooksAllowPrivate || cfg.Dev})
	if err != nil {
		return err
	}
	if !onboarding.GitAvailable() {
		slog.Warn("los envíos a repositorios externos no funcionarán: no hay `git` en el PATH de jighub o, en cloud, falta el usuario aislado (JIGHUB_GIT_SOCKET)")
	}
	if !onboarding.SSHAvailable() {
		slog.Warn("los envíos por ssh no funcionarán: no hay `ssh` en el PATH de jighub")
	}

	// Antes de arrancar la cola: lo que quedó de importar y del espejo entrante se cancela y se avisa.
	if err := imports.RetireImports(ctx, cfg.JigdRemoteURL()); err != nil {
		slog.Error("no se pudieron cancelar las importaciones pendientes; se intenta en el próximo arranque", "error", err)
	}

	// «Migrar desde GitHub» (docs/MIGRACION.md) usa el servicio de alta de proyectos, así que se conecta antes de armar la cola.
	srv.SetOnboarding(imports)
	migrations := srv.NewMigrations(q, master)
	migrations.SetOff(!cfg.Migrate)

	var osvSync jobs.OSVSyncer // nil con JIGHUB_OSV=off: no se descarga nada
	if cfg.OSV {
		osvSync = osv.NewSyncer(pool, osv.Config{URL: cfg.OSVURL, MaxBytes: cfg.OSVMaxMB << 20, DBMaxBytes: cfg.OSVDBMaxMB << 20, Dir: filepath.Join(cfg.DataDir, "osv")})
	}

	queuePool, err := db.ForQueue(ctx, pool)
	if err != nil {
		return err
	}
	defer cerrarPool(queuePool)
	srv.SetQueuePool(queuePool)
	rc, err := jobs.New(pool, q, jd, jobs.WithQueuePool(queuePool), jobs.WithMailer(mailer), jobs.WithWebhooks(srv.Webhooks()), jobs.WithOnboarding(imports),
		jobs.WithMigrations(migrations), jobs.WithSecurityNotices(hub), jobs.WithQueueSweep(srv), jobs.WithAccessExpiry(srv.Accounts()), jobs.WithLimitExpiry(srv), jobs.WithSpace(srv.Space()), jobs.WithPurge(srv.Conversation()), jobs.WithCopies(srv), jobs.WithAutoMerge(srv), jobs.WithAffectedNotices(srv), jobs.WithRestacks(srv), jobs.WithBackports(srv), jobs.WithReviewReminders(srv), jobs.WithSecrets(srv.Secrets()),
		jobs.WithAutomations(srv.Automations()),
		jobs.WithIssueExports(srv.IssueExports()), jobs.WithIssueLoads(srv.IssueLoads()), jobs.WithProjectExports(srv.ProjectExports()), jobs.WithScheduledDeletions(srv), jobs.WithScheduledReleases(srv),
		jobs.WithMaxImports(cfg.MaxImports), jobs.WithMaxIndexing(cfg.MaxIndexing), jobs.WithFreezeSync(srv.Freeze()), jobs.WithDeploymentTick(srv),
		jobs.WithProjectOrgs(strings.TrimRight(cfg.BaseURL, "/")), jobs.WithPush(srv.Push()), jobs.WithAuditStreams(srv.AuditStreams()), jobs.WithOSV(osvSync), taskClock(srv),
		jobs.WithInactiveAccounts(srv.Accounts()), // cuentas inactivas, si la administración lo encendió
		jobs.WithScimGroups(srv.Accounts()),       // altas de grupo SCIM que quedaron a medias
		jobs.WithUpdateCheck(cfg.UpdateCheckURL),
		jobs.WithCuts(srv.Cuts()),
		jobs.WithStopping(ctx), jobs.WithBell())
	if err != nil {
		return err
	}
	// Quien publica avisos arranca después de armar la cola: cada evento se guarda con su trabajo de reparto, y cada entrega
	// de webhook con el suyo.
	srv.Webhooks().SetEnqueuer(jobs.WebhookQueue{Client: rc, Pool: pool})
	go srv.Maintain(ctx)
	go srv.RunTraffic(ctx) // en todos los procesos: cada uno vuelca las visitas que contó
	go srv.RunCuts(ctx)    // cortar en jigd lo ya firmado de quien pierde acceso
	vivoDone := make(chan struct{})
	go func() { watcher.Run(ctx); close(vivoDone) }()
	migrations.Enqueue = jobs.EnqueueMigration(rc)
	srv.SetMigrations(migrations)
	go imports.SweepKeys(ctx)
	imports.EnqueuePushMirror = jobs.EnqueuePushMirror(rc)
	srv.Secrets().Later = jobs.ReviewSecrets(rc)
	imports.AfterRegister = func(ctx context.Context, p store.Project) {
		if _, err := rc.Insert(ctx, jobs.RefreshTrunkArgs{ProjectID: p.ID}, nil); err != nil {
			slog.Warn("alta: no se pudo pedir el índice del tronco", "proyecto", p.Slug, "error", err)
		}
	}
	srv.SetJobs(rc)
	// El supervisor arranca la cola cuando la base responde y la reinicia si se detiene, se atasca o cae PostgreSQL
	// (internal/jobs/supervisor.go). Al terminar espera a que pare el cliente antes de cerrar el pool.
	limits := append(jobs.QueueLimits(cfg.MaxIndexing), jobs.CopyQueueLimit(), jobs.AutoMergeQueueLimit()) // arriba van WithCopies y WithAutoMerge
	queue := jobs.NewSupervisor(rc, jobs.SupervisorConfig{
		Ping:         pool.Ping,
		Stalled:      jobs.StallProbe(pool, limits, 3*time.Minute),
		DrainTimeout: cfg.DrainTimeout,
	})
	obs.Default.Register(queue)
	obs.Default.Register(tope.Heavy)
	srv.SetQueueHealth(queue.Up)
	// Los avisos a la administración van fuera de la cola: tienen que poder decir que está parada.
	vigia := newHealth(cfg, pool, q, jd, mailer, srv, queue.Up)
	srv.SetHealth(vigia)
	srv.SetSupportReport(func(ctx context.Context) string { return informeSoporte(ctx, pool, jd) })
	srv.SetMailTest(func(ctx context.Context, to string) []comprobar.Resultado {
		return comprobar.CorreoEn(ctx, mailCfg, to)
	})
	srv.SetJobsControl(jobs.PoolControl{Pool: pool})
	srv.SetInstanceAccounts(func(ctx context.Context, f cuentas.Filtro) ([]cuentas.Cuenta, error) {
		return cuentas.Listar(ctx, pool, f, time.Now())
	})
	srv.SetIntegrity(func(ctx context.Context) integridad.Informe {
		return integridad.Revisar(ctx, pool, jd, cfg.DataDir, integridad.Opciones{})
	})
	go vigia.Run(rls.Maintenance(ctx, "avisos de la instalación"), lider.Es)
	queueCtx, stopQueue := context.WithCancel(ctx)
	queueDone := make(chan struct{})
	go func() { queue.Run(queueCtx); close(queueDone) }()
	defer func() { // si sale por un error de escucha; al apagarse ordenadamente ya paró
		stopQueue()
		select {
		case <-queueDone:
		case <-time.After(5 * time.Second):
		}
	}()

	// Por delante de todo: un nombre que no es el nuestro no llega a la web (internal/anfitrion).
	httpSrv := web.HTTPServer(cfg.Addr, anfitrion.Guardia(cfg.BaseURL, cfg.SitesDomain, srv.Handler())) // plazos y topes en internal/web/seguridad.go
	errc := make(chan error, 1)
	go func() { errc <- httpSrv.ListenAndServe() }()
	if vigia.Buscador != nil {
		go avisarBuscador(ctx, vigia.Buscador, 15*time.Second)
	}
	if n, err := q.CountUsers(ctx); err != nil {
		slog.Warn("no se pudo mirar si hay cuentas", "error", err)
	} else if n > 0 {
		if err := arranque.Marcar(cfg.DataDir); err != nil {
			slog.Warn("no se pudo apuntar en la carpeta de datos que la instalación ya tiene cuentas", "error", err)
		}
	} else if !auth.IPAddress(cfg.BaseURL) {
		// El código va en su propio campo: el registro tapa los «?codigo=» de las direcciones.
		slog.Warn("todavía no hay ninguna cuenta: la primera se crea en /registro con este código de instalación",
			"código", arranque.CodigoRegistro(master), "dirección", cfg.BaseURL+"/registro")
	}
	slog.Info("jighub escuchando", "dirección", cfg.Addr, "modo", cfg.Mode, "url", cfg.BaseURL, "versión", version)

	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return noEscucha(cfg.Addr, err)
		}
	case <-ctx.Done():
		drenar(stop, srv, httpSrv, queueDone, cfg.DrainTimeout, vivoDone)
	}
	return nil
}

// connectDB abre el pool que corresponde al modo: en cloud, con la organización de cada consulta puesta en la sesión.
func connectDB(ctx context.Context, cfg config.Config, opts ...db.Option) (*pgxpool.Pool, error) {
	if cfg.Mode == config.ModeCloud {
		return db.ConnectCloud(ctx, cfg.DatabaseURL, opts...)
	}
	return db.Connect(ctx, cfg.DatabaseURL, opts...)
}

func admin(args []string) error {
	if len(args) > 0 && args[0] == "comprobar" { // lee los ajustes y la base por su cuenta: un fallo suyo es parte del informe
		return adminComprobar(args[1:], os.Stdout)
	}
	if len(args) > 0 && args[0] == "diagnostico" { // igual: tiene que salir aunque los ajustes o la base fallen
		return adminDiagnostico(args[1:], os.Stdout)
	}
	if len(args) > 0 && args[0] == "integridad" {
		return adminIntegridad(args[1:], os.Stdout)
	}
	if len(args) == 0 || !slices.Contains([]string{"crear-dueno", "reparar-dueno", "enlace", "rotar-claves", "dos-pasos-quitar", "redes-quitar", "cerrar-sesiones", "colas", "mantenimiento", "aviso", "registro", "cuentas", "inactivas", "aviso-entrada", "limites", "alertas", "uso", "importaciones", "migraciones-pendientes", "migrar", "purgados-rehacer", "rotar-secreto", "claves", "retencion", "topes", "cuotas", "medicion", "lecturas", "proyecto", "codigo-registro", "empezar-de-cero", "clave-perdida", "comprobar-arranque"}, args[0]) ||
		(args[0] == "crear-dueno" && len(args) < 2) {
		return errors.New("uso: jighub admin crear-dueno <usuario> [nombre] | codigo-registro | empezar-de-cero --confirmar | clave-perdida --confirmar | reparar-dueno [usuario] | enlace [usuario] | rotar-claves [--ya] | dos-pasos-quitar <usuario> | redes-quitar <organización> | cerrar-sesiones <usuario>|--todas [--con-tokens] | colas [reintentar] | mantenimiento [activar|quitar] | aviso [poner|quitar] | aviso-entrada [poner <texto>|- | quitar] | registro [cerrar|invitacion|como-config|dominios …|bloqueados …] | cuentas | limites [poner <límite> <n> | quitar <límite>] | alertas [poner <comprobación> … | quitar <comprobación>] | uso [--dias <n>] [--json | --csv organizaciones|cuentas] | inactivas [--dias <n> | automatico <días|apagado>] | importaciones [olvidar <id>] | migraciones-pendientes | migrar | purgados-rehacer | rotar-secreto [--probar] | proyecto motor <org/proyecto> <nombre-nuevo-en-jig> [--confirmar] | claves [renovar <nombre>] | retencion [<registro> <número>] | topes [visibilidad|privado|dias-token <valor>] | cuotas [<organización> [fijar|quitar|plan …]] | lecturas encender|apagar | medicion [--mes AAAA-MM] [--json | --csv] | comprobar [--correo destino] | comprobar-arranque | diagnostico | integridad [--sumas]")
	}
	cfg, err := config.FromEnv()
	if err != nil {
		return err
	}
	if err := secretbox.DeclararAnterior(cfg.SecretKey, cfg.SecretKeyAnterior); err != nil {
		return err
	}
	ctx := context.Background()
	pool, err := connectDB(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()
	ctx = rls.Maintenance(ctx, "órdenes de administración en la terminal")
	if args[0] == "comprobar-arranque" {
		return adminComprobarArranque(ctx, cfg, pool, os.Stdout)
	}
	if escribeEnLaBase(args) {
		if err := arranque.Comprobar(ctx, pool, ajustesDeArranque(cfg, true)); err != nil {
			return err
		}
	}
	if args[0] == "codigo-registro" {
		return adminCodigoRegistro(ctx, cfg, pool, os.Stdout)
	}
	if args[0] == "empezar-de-cero" {
		return adminEmpezarDeCero(ctx, cfg, pool, args[1:], os.Stdout)
	}
	if args[0] == "clave-perdida" {
		return adminClavePerdida(ctx, cfg, pool, args[1:], os.Stdout)
	}
	if args[0] == "migraciones-pendientes" {
		p, err := db.MigracionesPendientes(ctx, pool)
		if err != nil {
			return err
		}
		return informarMigraciones(os.Stdout, p)
	}
	if args[0] == "migrar" {
		if cfg.Mode == config.ModeCloud { // las tablas tienen que nacer del rol de la aplicación
			if err := rls.VerifyRole(ctx, pool); err != nil {
				return err
			}
		}
		return db.Migrate(ctx, pool, pasosDeMigracion(cfg)...)
	}
	if args[0] == "purgados-rehacer" { // la lista de lo eliminado se perdió o quedó cortada: se completa desde la base
		n, aside, err := purgados.In(cfg.DataDir).Rebuild(ctx, store.New(pool))
		if err != nil {
			return err
		}
		if aside != "" {
			fmt.Fprintf(os.Stderr, "la lista tenía líneas que no se entienden; el archivo anterior quedó en %s. Míralo: lo que digan esas líneas y la base no tenga no se vuelve a eliminar.\n", aside)
		}
		fmt.Fprintf(os.Stderr, "líneas añadidas a la lista de lo eliminado: %d\n", n)
		return nil
	}
	if args[0] == "rotar-secreto" {
		return adminRotarSecreto(ctx, cfg, pool, args[1:], os.Getenv(claveNueva), os.Stderr)
	}
	if args[0] == "retencion" {
		return adminRetencion(ctx, pool, args[1:], os.Stdout)
	}
	if args[0] == "topes" {
		return adminTopes(ctx, pool, args[1:], os.Stdout)
	}
	if args[0] == "cuotas" {
		return adminCuotas(ctx, cfg, pool, args[1:], os.Stdout)
	}
	if args[0] == "lecturas" {
		return adminLecturas(ctx, cfg, pool, args[1:], os.Stdout)
	}
	if args[0] == "proyecto" {
		return adminProyecto(ctx, cfg, pool, args[1:], os.Stdout)
	}
	if args[0] == "claves" {
		return adminClaves(ctx, cfg, pool, args[1:], os.Stdout)
	}
	if args[0] == "rotar-claves" {
		return adminRotateKeys(ctx, cfg, pool, args[1:], os.Stderr)
	}
	if args[0] == "dos-pasos-quitar" {
		return adminResetTwoFactor(ctx, cfg, pool, args[1:])
	}
	if args[0] == "redes-quitar" {
		return adminRemoveNetworks(ctx, pool, args[1:])
	}
	if args[0] == "cerrar-sesiones" {
		return adminCerrarSesiones(ctx, cfg, pool, args[1:], os.Stdout)
	}
	if args[0] == "colas" {
		return adminColas(ctx, pool, args[1:], os.Stdout)
	}
	if args[0] == "mantenimiento" {
		return adminMantenimiento(ctx, pool, args[1:], os.Stdout)
	}
	if args[0] == "registro" {
		return adminRegistro(ctx, pool, cfg.Signup, cfg.SignupDomains, args[1:], os.Stdout)
	}
	if args[0] == "aviso" {
		return adminAviso(ctx, pool, args[1:], os.Stdout)
	}
	if args[0] == "aviso-entrada" {
		return adminAvisoEntrada(ctx, pool, args[1:], os.Stdin, os.Stdout)
	}
	if args[0] == "inactivas" {
		return adminInactivas(ctx, pool, args[1:], os.Stdout)
	}
	if args[0] == "uso" {
		return adminUso(ctx, pool, args[1:], os.Stdout)
	}
	if args[0] == "medicion" {
		return adminMedicion(ctx, pool, args[1:], os.Stdout)
	}
	if args[0] == "limites" {
		return adminLimites(ctx, cfg, pool, args[1:], os.Stdout)
	}
	if args[0] == "alertas" {
		return adminAlertas(ctx, pool, args[1:], os.Stdout)
	}
	if args[0] == "cuentas" {
		return adminCuentas(ctx, pool, args[1:], os.Stdout)
	}
	if args[0] == "importaciones" {
		return adminImportaciones(ctx, pool, args[1:], os.Stdout)
	}
	a, err := auth.New(pool, store.New(pool), cfg.BaseURL, cfg.Secure())
	if err != nil {
		return err
	}
	if args[0] == "reparar-dueno" {
		return adminRepairOwner(ctx, a, cfg, args[1:])
	}
	var link string
	who := "el dueño"
	if args[0] == "crear-dueno" {
		org := store.UpsertOrgParams{Slug: cfg.OrgSlug, Name: cfg.OrgName, Private: !cfg.OrgPublic}
		if _, err := a.CreateOwner(ctx, args[1], strings.Join(args[2:], " "), org); err != nil {
			return err
		}
		if errMarca := arranque.Marcar(cfg.DataDir); errMarca != nil {
			fmt.Fprintln(os.Stderr, "aviso: no se pudo apuntar en la carpeta de datos que la instalación ya tiene cuentas:", errMarca)
		}
		link, err = a.RecoveryLink(ctx, cfg.BaseURL)
	} else if len(args) > 1 {
		who = "esa persona"
		link, err = a.RecoveryLinkFor(ctx, cfg.BaseURL, args[1])
	} else {
		link, err = a.RecoveryLink(ctx, cfg.BaseURL)
	}
	if err != nil {
		return err
	}
	fmt.Println(link)
	fmt.Fprintln(os.Stderr, "Vale una vez y vence en 15 minutos. Quien lo abra entra como "+who+": no lo compartas.")
	if args[0] == "crear-dueno" {
		fmt.Fprintln(os.Stderr, ownerNextSteps(cfg.BaseURL))
	}
	return nil
}

// ownerNextSteps es lo que sigue al enlace de «crear-dueno»: quien instala no tiene todavía ninguna pantalla que se lo diga.
func ownerNextSteps(base string) string {
	base = strings.TrimRight(base, "/")
	if auth.IPAddress(base) {
		return "Con una dirección IP no hay passkeys: para volver a entrar usa GitHub o SSO, o saca otro enlace con «jighub admin enlace <usuario>». " +
			"Activa la verificación en dos pasos en " + base + "/ajustes/seguridad y sigue en " + base + "/bienvenida para el primer proyecto y tu equipo."
	}
	return "Después: añade una passkey en " + base + "/ajustes/seguridad (sin ella no hay cómo volver a entrar sin otro enlace) y sigue en " +
		base + "/bienvenida para el primer proyecto y tu equipo."
}

// adminRepairOwner deja en la organización de la instalación a quien la administra y no figura en ella.
func adminRepairOwner(ctx context.Context, a *auth.Service, cfg config.Config, args []string) error {
	if len(args) > 1 {
		return errors.New("uso: jighub admin reparar-dueno [usuario]")
	}
	u, role, added, err := a.RepairOwner(ctx, strings.Join(args, ""), cfg.OrgSlug)
	if err != nil {
		return err
	}
	if added {
		fmt.Fprintf(os.Stderr, "@%s queda en la organización «%s» con el rol %s.\n", u.Handle, cfg.OrgSlug, role)
	} else {
		fmt.Fprintf(os.Stderr, "@%s ya estaba en la organización «%s» con el rol %s: no se cambia nada.\n", u.Handle, cfg.OrgSlug, role)
	}
	return nil
}

// adminRotateKeys rota la clave de firma de los tokens hacia jigd. La nueva se publica antes de firmar con ella y la anterior
// sigue publicada 24 horas en /.well-known/jwks.json, de donde jigd lee las claves (`jwks`): no hay nada más que copiar. Con
// --ya (clave comprometida) la nueva firma al momento y las demás dejan de publicarse.
func adminRotateKeys(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, args []string, out io.Writer) error {
	now := len(args) == 1 && args[0] == "--ya"
	if len(args) != 0 && !now {
		return errors.New("uso: jighub admin rotar-claves [--ya]")
	}
	master, err := secretbox.LoadExistingMasterKey(cfg.SecretKey, cfg.DataDir)
	if err != nil {
		return err
	}
	keys, err := tokens.NewKeyring(ctx, store.New(pool), master)
	if err != nil {
		return err
	}
	if now {
		kid, err := keys.RotateNow(ctx)
		if err != nil {
			return err
		}
		fmt.Fprintln(out, "clave nueva activa:", kid)
		fmt.Fprintln(out, "las anteriores ya no se publican; hasta que jigd relea las claves (un minuto) rechazará lo firmado con la nueva")
		return nil
	}
	kid, err := keys.Rotate(ctx)
	if err != nil {
		return err
	}
	fmt.Fprintln(out, "clave nueva publicada:", kid)
	fmt.Fprintf(out, "se firma con ella dentro de %d minutos; la anterior sigue publicada 24 horas\n", int(tokens.KeyActivateAfter.Minutes()))
	return nil
}

// healthcheck consulta /salud en la dirección en la que escucha este mismo proceso. La imagen no lleva curl ni shell.
func healthcheck() error {
	addr := os.Getenv("JIGHUB_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return noEscucha(addr, err)
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	c := http.Client{Timeout: 4 * time.Second}
	resp, err := c.Get("http://" + net.JoinHostPort(host, port) + "/salud")
	if err != nil {
		return fmt.Errorf("jighub no contesta en el puerto %s (JIGHUB_ADDR): mira que «serve» siga en marcha y su registro. Detalle: %w", port, err) // idioma: no
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("/salud respondió %d: mira el registro de jighub o ejecuta «jighub admin comprobar»", resp.StatusCode) // idioma: no
	}
	return nil
}

// noEscucha dice por qué no se puede usar JIGHUB_ADDR y qué hacer.
func noEscucha(addr string, err error) error {
	pista := "se espera host:puerto, como 127.0.0.1:8080" // idioma: no
	var dns *net.DNSError
	switch {
	case errors.Is(err, syscall.EADDRINUSE):
		pista = "ese puerto ya está ocupado (quizá otro jighub sigue en marcha): páralo o pon otro puerto" // idioma: no
	case errors.Is(err, syscall.EACCES):
		pista = "sin permiso para ese puerto (los menores de 1024 lo exigen): usa uno mayor y pon el proxy delante" // idioma: no
	case errors.Is(err, syscall.EADDRNOTAVAIL), errors.As(err, &dns):
		pista = "esa dirección no es de este equipo: usa 127.0.0.1, 0.0.0.0 o una IP suya" // idioma: no
	}
	return fmt.Errorf("no se puede escuchar en JIGHUB_ADDR=%q: %s. Detalle: %w", addr, pista, err) // idioma: no
}

// taskClock activa el reloj de las tareas en runners cuando el servidor las tiene (hace falta jigd).
func taskClock(srv *web.Server) jobs.Option {
	if runs := srv.TaskRuns(); runs != nil {
		return jobs.WithTasks(runs)
	}
	return jobs.WithTasks(nil)
}
