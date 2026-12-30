package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
	_ "time/tzdata"

	"github.com/iomgaa-ycz/godwit/internal/admin"
	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/authapi"
	"github.com/iomgaa-ycz/godwit/internal/budgetsapi"
	"github.com/iomgaa-ycz/godwit/internal/buildinfo"
	"github.com/iomgaa-ycz/godwit/internal/config"
	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/persist"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
	"github.com/iomgaa-ycz/godwit/internal/logsink"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
	"github.com/iomgaa-ycz/godwit/internal/redact"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/codexauth"
	"github.com/iomgaa-ycz/godwit/internal/watcher"
	"github.com/iomgaa-ycz/godwit/web"

	_ "github.com/iomgaa-ycz/godwit/plugins/all"
)

const (
	readHeaderTimeout = 30 * time.Second
	idleTimeout       = 5 * time.Minute

	pluginStopWait = 30 * time.Second

	secretEnvMigration = "; set admin.state_dir and create the first administrator with 'godwit admin init' or the bootstrap token file" //nolint:gosec
)

func loadConfigError(configPath string, err error) error {
	if config.IsReadFailure(err) {
		return fmt.Errorf("load configuration: %w", err)
	}
	reason := config.Reason(err)
	if strings.HasPrefix(reason, "admin.secret_env ") {
		reason += secretEnvMigration
	}
	return fmt.Errorf("load configuration %s: %s", configPath, reason)
}

func loadAccountsError(err error) error {
	if bad := (*config.InvalidAccountFileError)(nil); errors.As(err, &bad) {
		return fmt.Errorf("load accounts %s: %s", bad.Path, config.ReasonAccountFile)
	}
	return fmt.Errorf("load accounts: %w", err)
}

func run(ctx context.Context, configPath string, log *slog.Logger, notices io.Writer, loginConfigs ...admin.LoginConfig) error {
	log = slog.New(redact.WrapHandler(log.Handler()))
	softLimit, softLimitSource := applyMemoryLimit()
	cfg, err := config.Load(configPath)
	if err != nil {
		return loadConfigError(configPath, err)
	}
	var identities *store.Store
	var browser admin.BrowserConfig
	if cfg.Admin != nil {
		identities, err = store.Open(cfg.Admin.StateDir)
		if err != nil {
			return fmt.Errorf("open management state: %w", err)
		}
		defer func() {
			if err := identities.Close(); err != nil {
				log.Error("closing the management state failed", "err", err)
			}
		}()
		browser.TrustedProxies, err = cfg.Admin.TrustedPrefixes()
		if err != nil {
			return fmt.Errorf("load management trusted proxies: %w", err)
		}
		assets, index, assetsErr := web.Assets()
		if assetsErr != nil {
			return fmt.Errorf("load console assets: %w", assetsErr)
		}
		browser.Page = admin.NewConsole(assets, index, consoleStub)
		if cfg.Admin.AllowRemote && cfg.Admin.TrustedProxies == nil {
			log.Info("management trusts loopback and private-network proxies for X-Forwarded-Proto; set admin.trusted_proxies to a list, or [] to trust none")
		}
	}
	g := hook.NewGuard(log)
	if counted, ok := log.Handler().(interface{ ReportTo(func(string, uint64)) }); ok {
		counted.ReportTo(func(event string, n uint64) { g.Add(hook.Key{Slot: logsink.Slot, Event: event}, n) })
	}
	sourceTags := &accountSourceTags{}
	costs := pricingapi.NewRelay(pricingapi.RelayAttempts, pricingapi.RelayCalls)
	provides := map[string]any{
		authapi.AccountSourceTagsService: sourceTags,
		pricingapi.ServiceCosts:          costs.Reader(),
		pricingapi.ServiceCostsWriter:    costs.Writer(),
		budgetsapi.ServiceHost:           emptyBudgetsHost{costs: costs},
	}
	authSnapshot := &adminAuthSnapshot{identities: identities}
	if identities != nil {
		provides[authapi.AdminAuthSnapshotService] = authSnapshot
		cfg.Options, err = cfg.Options.WithStoredProjects(admin.StoredProjects(identities))
		if err != nil {
			return fmt.Errorf("config file %s: %w", configPath, err)
		}
	}
	rt, err := pluginrt.NewWithHost(contract.Registered(), g, log, pluginrt.Host{
		Reads:    []string{ledgerapi.ServiceName, authapi.ServiceName, authapi.StoredKeysService, pricingapi.ServiceTable},
		Provides: provides,
	})
	if err != nil {
		return fmt.Errorf("build the plugin runtime: %w", err)
	}

	if err := rt.Reconcile(cfg.Plugins); err != nil {
		return fmt.Errorf("config file %s: %w", configPath, err)
	}
	if err := rt.CheckActive(cfg.Plugins); err != nil {
		return fmt.Errorf("config file %s: %w", configPath, err)
	}

	accts, accountHashes, err := config.LoadAccounts(cfg.DataDir, log)
	if err != nil {
		return loadAccountsError(err)
	}
	table, err := account.New(accts)
	if err != nil {
		return nameAccountFiles(err, cfg.DataDir, accts)
	}
	sourceTags.table.Store(table)

	files := openDiscoveryFiles(cfg.DataDir, log, func(event string) {
		g.Count(hook.Key{Slot: engine.SlotEngine, Event: event})
	})
	if files.enabled() {
		set, release := rt.Acquire()
		lists := func(adapter string) bool {
			up, ok := set.Upstream(adapter)
			if !ok {
				return false
			}
			_, ok = up.Impl.(contract.ModelLister)
			return ok
		}
		files.load(table, lists)
		release()
	}
	table.SetListSink(files.sink())

	saver := persist.NewSaver(rt, table, g, log)
	where, err := saver.Restore(context.WithoutCancel(ctx), cfg.Options.AllowMemoryOnlyState, time.Now())
	if err != nil {
		return fmt.Errorf("restore state: %w", err)
	}
	eng, err := engine.New(rt, table, saver, g, log, cfg.Options, cfg.Plugins)
	if err != nil {
		return nameAccountFiles(err, cfg.DataDir, accts)
	}
	costs.SetProcessStart(eng.ProcessStart())
	authSnapshot.engine.Store(eng)
	if identities != nil {
		if err := eng.SetPluginCheck(admin.CheckKeyIDs(identities)); err != nil { //nolint:contextcheck
			return fmt.Errorf("config file %s: %w", configPath, err)
		}
	}

	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", cfg.Listen)
	if err != nil {

		if ctx.Err() != nil && errors.Is(err, context.Canceled) {
			log.Info("stopped before the server started listening", "err", err)
			return nil
		}
		return fmt.Errorf("config file %s: %w", configPath, err)
	}

	if identities != nil {
		if err := announceBootstrap(identities, log, notices); err != nil {
			return errors.Join(err, ln.Close())
		}
	}

	pluginIDs := make([]string, len(cfg.Plugins))
	for i, e := range cfg.Plugins {
		pluginIDs[i] = e.ID
	}
	accountIDs := make([]string, len(accts))
	for i, a := range accts {
		accountIDs[i] = a.ID
	}

	eng.ProcessRecord(contract.ProcessStarted, version, false)
	eng.RestoredRecords()
	pricing := pricingConfig(rt, table)
	checkPricing := func() { warnUnknownPricedAccounts(log, pricing) }
	w, err := watcher.Start(ctx, watcher.Params{
		ConfigPath: configPath, ConfigHash: cfg.SourceHash,
		Listen: cfg.Listen, DataDir: cfg.DataDir, AccountHashes: accountHashes,
		ShutdownWait: cfg.ShutdownWait, Events: cfg.Events, Engine: eng, Guard: g, Log: log, Admin: cfg.Admin,
		Reloaded: checkPricing,
	})
	if err != nil {
		return errors.Join(fmt.Errorf("start the hot reload: %w", err), ln.Close())
	}
	saver.Start()
	queries := eng.StartQuotaQueries(ctx)
	restorations := eng.StartQuotaRestorations(ctx)
	manual := eng.StartManualRestorations(ctx)
	discovery := eng.StartModelDiscovery(ctx)
	var management http.Handler
	var loginHandler *admin.Handler
	if cfg.Admin != nil {
		h := admin.New(identities, cfg.Admin.AllowRemote, eng, manual, w, g, log, admin.WriteConfig{DataDir: cfg.DataDir, Validator: eng, Hashes: w, Discovery: discovery, DiscoveryDir: files.enabled()}, admin.CallsConfig{Ledger: ledgerQuery(rt)}, admin.ReadConfig{
			Version: buildinfo.Version, ConfigPath: absoluteConfigPath(configPath), DataDir: cfg.DataDir, Listen: cfg.Listen,
			Calls: eng, Gateway: func() admin.GatewayView { return eng.AdminView() }, Plugins: rt, Reloads: w, Events: w.Events,
		}, admin.TeamConfig{Projects: eng, SourceTags: sourceTags}, pricing)
		loginConfig := admin.LoginConfig{
			Factory: func(globalProxy func() string) admin.LoginClient {
				return codexauth.NewClient(codexauth.WithGlobalProxy(globalProxy))
			},
			GlobalProxy: eng.CurrentProxy,
		}
		if len(loginConfigs) != 0 {
			loginConfig.Factory = loginConfigs[0].Factory
		}
		h.ConfigureLogins(loginConfig)
		h.ConfigureBrowser(browser)
		defer h.Close()
		management = h
		loginHandler = h
	}

	log.Info("godwit started", "version", version, "config", configPath, "data_dir", cfg.DataDir,
		"plugins", pluginIDs, "accounts", accountIDs, "state", where, "addr", ln.Addr().String(),
		"memory_limit", softLimit, "memory_limit_source", softLimitSource)
	checkPricing()
	held, serveErr := serve(ctx, newServer(hostHandler(eng, management, eng), log), ln, log, w, func() <-chan struct{} {
		if loginHandler != nil {
			loginHandler.StopLogins()
		}
		queriesDone := queries.StopDispatch()
		restorationsDone := restorations.StopDispatch()
		manualDone := manual.StopDispatch()
		discoveryDone := discovery.StopDispatch()
		done := make(chan struct{})
		go func() {
			<-queriesDone
			<-restorationsDone
			<-manualDone
			<-discoveryDone
			close(done)
		}()
		return done
	})

	eng.ProcessRecord(contract.ProcessStopped, version, !held.requests && !held.reload)
	discovery.DrainListWrites()
	var finalErr error
	if err := saver.Final(); err != nil { //nolint:contextcheck
		finalErr = fmt.Errorf("the final save of the state failed, so changes since the previous save may be lost: %w", err)
	}

	stopPlugins(ctx, rt, held, log)
	return errors.Join(serveErr, finalErr)
}

type accountSourceTags struct{ table atomic.Pointer[account.Table] }

var _ authapi.AccountSourceTags = (*accountSourceTags)(nil)

func (s *accountSourceTags) AccountSourceTags() authapi.AccountSourceTagsSnapshot {
	table := s.table.Load()
	if table == nil {
		return authapi.AccountSourceTagsSnapshot{}
	}
	return authapi.AccountSourceTagsSnapshot(table.SourceTags())
}

type adminAuthSnapshot struct {
	identities *store.Store
	engine     atomic.Pointer[engine.Engine]
}

var _ authapi.AdminAuthSnapshot = (*adminAuthSnapshot)(nil)

func (s *adminAuthSnapshot) AuthSnapshot() *store.AuthSnapshot {
	snapshot := s.identities.AuthSnapshot()
	if eng := s.engine.Load(); eng != nil {
		return snapshot.WithConfigProjects(eng.ConfiguresProject)
	}
	return snapshot
}

func announceBootstrap(identities *store.Store, log *slog.Logger, notices io.Writer) error {
	path, expires, active, err := identities.EnsureBootstrapToken(time.Now())
	if err != nil {
		return fmt.Errorf("prepare the management bootstrap token: %w", err)
	}
	if !active {
		return nil
	}
	until := expires.UTC().Format(time.RFC3339)
	log.Info("management has no administrator yet", "bootstrap_token_file", path, "expires_at", until)
	notice := fmt.Sprintf("godwit: no administrator exists yet; open /admin/ and enter the one-time token stored in %s before %s, or stop the server and run 'godwit admin init'\n", path, until)
	if _, err := io.WriteString(notices, notice); err != nil {
		return fmt.Errorf("write the management bootstrap notice: %w", err)
	}
	return nil
}

func absoluteConfigPath(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	return abs
}

func nameAccountFiles(err error, dataDir string, accts []account.Account) error {
	pairs := make([]string, 0, 2*len(accts))
	for _, a := range accts {
		pairs = append(pairs, fmt.Sprintf("account %q", a.ID),
			fmt.Sprintf("account %q (file %s)", a.ID, config.AccountPath(dataDir, a.ID)))
	}
	return errors.New(strings.NewReplacer(pairs...).Replace(err.Error()))
}

func newServer(h http.Handler, log *slog.Logger) *http.Server {
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,

		ErrorLog: slog.NewLogLogger(log.Handler(), slog.LevelError),
	}
}

type left struct {
	requests bool

	reload bool
}

func serve(ctx context.Context, srv *http.Server, ln net.Listener, log *slog.Logger, w *watcher.Watcher, stopQueries func() <-chan struct{}) (left, error) {
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	var serveErr error
	select {
	case <-ctx.Done():
	case err := <-served:
		serveErr = fmt.Errorf("serve: %w", err)
		log.Error("the server stopped serving; draining the requests in flight", "err", serveErr)
	}

	queriesStopped := stopQueries()
	l, shutErr := drain(ctx, srv, log, w)
	<-queriesStopped
	if serveErr == nil {
		if err := <-served; !errors.Is(err, http.ErrServerClosed) {
			serveErr = fmt.Errorf("serve: %w", err)
		}
	}
	return l, errors.Join(serveErr, shutErr)
}

func drain(ctx context.Context, srv *http.Server, log *slog.Logger, w *watcher.Watcher) (left, error) {
	wait := w.ShutdownWait()
	began := time.Now()
	log.Info("shutting down: no new requests are accepted; waiting for the requests in flight",
		"shutdown_wait", wait.String())

	step1, cancel1 := context.WithTimeout(context.WithoutCancel(ctx), wait)
	defer cancel1()
	step2, cancel2 := context.WithCancel(step1)
	defer cancel2()
	reloadStopped := make(chan error, 1)
	go func() { reloadStopped <- w.StopWithin(step2) }()
	shutErr := srv.Shutdown(step1)
	cancel2()
	reloadErr := <-reloadStopped

	var l left
	var err error
	switch {
	case shutErr == nil:
	case errors.Is(shutErr, context.DeadlineExceeded):
		l.requests = true
	default:
		err = fmt.Errorf("shut the server down: %w", shutErr)
	}
	if reloadErr != nil {
		l.reload = true
		log.Warn("the hot reload was still running when the wait for the requests in flight ended; it is not waited for any longer",
			"err", reloadErr)
	}
	took := time.Since(began).Round(time.Millisecond).String()
	if l.requests {
		log.Warn("shutdown did not finish in time; requests still in flight are cut off when the process exits",
			"shutdown_wait", wait.String(), "elapsed", took, "within_limit", false)
	} else {
		log.Info("shutdown: the requests in flight are done", "elapsed", took, "within_limit", true)
	}
	return l, err
}

func stopPlugins(ctx context.Context, rt *pluginrt.Runtime, l left, log *slog.Logger) {
	if l.reload || l.requests {
		rt.ReportSkippedObserverStop()
		log.Warn("the plugin runtime is not stopped; the exit of the process releases what the plugins hold",
			"hot_reload_running", l.reload, "requests_in_flight", l.requests)
		return
	}
	stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), pluginStopWait)
	defer cancel()
	if err := rt.Stop(stop); err != nil {
		log.Warn("stopping the plugin runtime did not finish in time; the exit of the process releases what is left",
			"wait", pluginStopWait.String(), "err", err)
	}
}

type modelLister interface {
	ServeModelList(http.ResponseWriter, *http.Request)
}

func hostHandler(model, management http.Handler, models modelLister) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/admin" || strings.HasPrefix(r.URL.Path, "/admin/") {
			if management == nil {
				http.NotFound(w, r)
				return
			}
			management.ServeHTTP(w, r)
			return
		}
		if r.URL.Path == "/v1/models" || strings.HasPrefix(r.URL.Path, "/v1/models/") {
			models.ServeModelList(w, r)
			return
		}
		model.ServeHTTP(w, r)
	})
}

type emptyBudgetsHost struct{ costs *pricingapi.Relay }

var (
	_ budgetsapi.Host = emptyBudgetsHost{}

	noStoredRules budgetsapi.StoredRules
)

func (h emptyBudgetsHost) ProcessStart() time.Time { return h.costs.ProcessStart() }

func (emptyBudgetsHost) StoredRules() *budgetsapi.StoredRules { return &noStoredRules }

func (emptyBudgetsHost) KeyLineage(string) (parentID, userID string, ok bool) { return "", "", false }

func (emptyBudgetsHost) Routes(string) []budgetsapi.Route { return nil }

func (emptyBudgetsHost) ServedModel(string, string) (string, bool) { return "", false }

func (emptyBudgetsHost) ListPrices() (budgetsapi.ListPrices, string, bool) { return nil, "", false }
