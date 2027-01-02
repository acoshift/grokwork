package web

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/moonrhythm/hime"

	"github.com/acoshift/grokwork/internal/apitoken"
	"github.com/acoshift/grokwork/internal/apns"
	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/clickup"
	"github.com/acoshift/grokwork/internal/codetree"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/deploy"
	"github.com/acoshift/grokwork/internal/errsrc/deploys"
	"github.com/acoshift/grokwork/internal/errsrc/gcperr"
	sentrycli "github.com/acoshift/grokwork/internal/errsrc/sentry"
	"github.com/acoshift/grokwork/internal/filestore"
	"github.com/acoshift/grokwork/internal/gcs"
	"github.com/acoshift/grokwork/internal/gdrive"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/grokrun"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/identity"
	"github.com/acoshift/grokwork/internal/iosdevice"
	"github.com/acoshift/grokwork/internal/linear"
	"github.com/acoshift/grokwork/internal/logintoken"
	"github.com/acoshift/grokwork/internal/sessionstore"
	"github.com/acoshift/grokwork/internal/spend"
)

//go:embed templates/login.tmpl
var templateFS embed.FS

//go:embed static/*
var staticFS embed.FS

// Server is the private-network admin UI.
type Server struct {
	cfg         *config.Config
	sessions    *sessionstore.Store
	history     *history.Store
	bot         *bot.Bot
	app         *hime.App
	webSessions *sessionStore
	webUsers    *userStore   // durable name/avatar; survives logout
	avatars     *avatarStore // copies of the pictures
	foundNames  sync.Map     // actor id → name, of people without a profile (personName)
	oauth       DiscordOAuth // nil → HTTPDiscordOAuth
	oauthGoogle GoogleOAuth  // nil → HTTPGoogleOAuth
	oauthGitHub GitHubOAuth  // nil → HTTPGitHubOAuth
	audit       *audit.Logger
	// identity resolves a login to the account it belongs to, at the one place a
	// web actor id is minted (oauthCallback). It is the bot's instance, not a
	// second one over the same file — see bot.SetIdentity.
	identity   *identity.Store
	mcpUploads userMCPUploads
	// mcpDownloads holds one-time links to session files for user MCP clients.
	mcpDownloads userMCPDownloads
	// mcpStarts makes a repeated start with the same idempotencyKey return the first result.
	mcpStarts *startKeys
	mcpWaits  userMCPWaits
	// deployChats has the project-agent chat that asked for a deploy, by run id. A
	// restart ends the deploys too, so it is not stored.
	deployChats sync.Map
	// stopping ends open session_wait calls: once the bot stops too, a run that
	// goes on after the restart looks idle.
	stopping  atomic.Bool
	apiTokens *apitoken.Store
	// loginTokens are browser login credentials. They are not apiTokens.
	// HTTP Authorization: Bearer consumers are POST /mcp/user (user MCP)
	// and /api/user/v1 (signed-in JSON). Cookie login and /api/v1 never
	// accept a gl_ Bearer.
	loginTokens     *logintoken.Store
	iosDevices      *iosdevice.Store
	webPush         *webPush
	userAPILimit    *userAPIAuthLimiter
	apnsMu          sync.Mutex
	apnsCli         *apns.Client
	apnsFingerprint string
	apnsHTTP        *http.Client
	apnsHost        string
	iosPushOnce     sync.Once
	livePushMu      sync.Mutex
	livePushLast    map[string]string
	// Test injectables (nil → production defaults).
	ghRunner   ghpr.Runner
	codeRunner codetree.Runner
	gcsRunner  gcs.Runner
	// githubImageGet, when set, replaces the authenticated GitHub image GET.
	githubImageGet func(ctx context.Context, rawURL string) (contentType string, body []byte, err error)
	ghTokenMu      sync.Mutex
	ghToken        string
	ghTokenUntil   time.Time
	githubImgMu    sync.Mutex
	githubImgCache map[string]githubImageCacheEntry
	// Drive Files injectables (nil → production JWT + default HTTP clients).
	driveHTTP *http.Client
	driveAuth gdrive.TokenSource
	// filesBackendFn, when set, replaces filesBackend construction (unit tests).
	filesBackendFn func(filestore.Target) (filestore.Backend, error)
	deploys        *deploy.Engine
	// deployScanLimit bounds the /deploys board's fold over the run store
	// (0 → deploy.DefaultLaneScanLimit); tests shrink it to reach the clipped
	// path without writing hundreds of records.
	deployScanLimit int
	linearNew       func(apiKey string) *linear.Client
	clickupNew      func(apiKey string) *clickup.Client
	// Official vendor pricing docs (nil/empty → xAI + Anthropic markdown
	// URLs + 15s client). Tests point these at httptest.Server.
	officialRateHTTP *http.Client
	officialRateURLs config.OfficialRateURLs
	deploysNew       func(opts deploys.Options) *deploys.Client
	sentryNew        func(token, org, project, baseURL string) *sentrycli.Client
	gcpNew           func(project string) *gcperr.Client
	// Fix-with-Grok rate limit (lazy init).
	startLimit *startRateLimiter
	// PR raw-patch cache (the file list and each file share one gh pr diff).
	prPatchMu sync.Mutex
	prPatches map[string]prPatchEntry
	// Spend rollup cache. The key (history rev, filters, visibility, rates) lives
	// in spend.go; a hit must not walk history.
	spendMu      sync.Mutex
	spendReports map[spendCacheKey]spend.Report
	refs         refCache // what GitHub said of links (refs.go)
	// Short-TTL GitHub issue list cache (repeated reads share one gh call).
	issueListMu sync.Mutex // guards issueLists and openIssues
	openIssues  map[string]openIssueCount
	issueLists  map[string]issueListCacheEntry
	// Short-TTL GitHub Actions caches (run list + workflows list).
	actionsRunsMu      sync.Mutex
	actionsRuns        map[string]actionsRunsCacheEntry
	actionsWorkflowsMu sync.Mutex
	actionsWorkflows   map[string]actionsWorkflowsCacheEntry
	// Test injectable; nil → grokrun.SuggestConflictResolution.
	suggestConflict func(ctx context.Context, cli grokrun.CLI, cwd string, timeout time.Duration, files []string, target, sha string, hooks *grokrun.SuggestStreamHooks) (string, error)
	// deploysCLI, when set, replaces exec of the deploys binary (errors token mint).
	deploysCLI deploys.CLIRunner
	// cloneRepo, when set, replaces git/gh clone for adding a project.
	// nil → gitworktree.CloneAt.
	cloneRepo func(ctx context.Context, remote, dest, branch string) error
	// repoJobs are the repositories on their way into a project.
	repoJobs *repoJobs
	// projectCreateMu serializes making a project's folder and registering it.
	// It is not held across other config writes, or a clone.
	projectCreateMu sync.Mutex
	// liveMu guards liveCache. SSE connections share host-wide fingerprints so
	// an idle tab does not re-walk sessions, history, and boards every 2s.
	liveMu    sync.Mutex
	liveCache liveRevCache
}

// New builds a hime app that serves the web app, its JSON API, login, and SSE.
func New(cfg *config.Config, sessions *sessionstore.Store, hist *history.Store, b *bot.Bot) *Server {
	if err := cfg.ValidateWebAuth(); err != nil {
		panic("web: " + err.Error())
	}
	webSess, err := newSessionStore(cfg.DataDir)
	if err != nil {
		panic("web: session store: " + err.Error())
	}
	webUsers, err := newUserStore(cfg.DataDir)
	if err != nil {
		panic("web: user store: " + err.Error())
	}
	auditLog, err := audit.New(cfg.DataDir)
	if err != nil {
		panic("web: audit: " + err.Error())
	}
	deployEngine, err := deploy.NewEngine(cfg, cfg.DataDir)
	if err != nil {
		panic("web: deploy engine: " + err.Error())
	}
	tokens, err := apitoken.New(cfg.DataDir)
	if err != nil {
		panic("web: api tokens: " + err.Error())
	}
	if _, err := tokens.BootstrapFromEnv(); err != nil {
		fmt.Fprintf(os.Stderr, "[warn] api token bootstrap: %v\n", err)
	}
	loginTokens, err := logintoken.New(cfg.DataDir)
	if err != nil {
		panic("web: login tokens: " + err.Error())
	}
	iosDevices, err := iosdevice.New(cfg.DataDir)
	if err != nil {
		panic("web: ios devices: " + err.Error())
	}
	s := &Server{cfg: cfg, sessions: sessions, history: hist, bot: b, webSessions: webSess, webUsers: webUsers, avatars: newAvatarStore(cfg.DataDir), audit: auditLog, deploys: deployEngine, identity: b.Identity(), apiTokens: tokens, loginTokens: loginTokens, iosDevices: iosDevices, webPush: newWebPush(cfg.DataDir), mcpStarts: newStartKeys(cfg.DataDir), repoJobs: newRepoJobs()}
	sweepIncoming(cfg.ReposRoot())
	b.SetProjectAgentHost(s)
	b.SetNextStepHost(s)
	b.SetPersonNames(s.personName)
	s.wireDeployNotifier()
	s.startIOSPush()
	s.startErrorWatch()
	app := cloneWebApp()
	app.Address(cfg.ListenAddr())
	// SSE needs an unbounded write timeout; other requests finish quickly.
	app.Server().WriteTimeout = 0
	app.Server().ReadTimeout = 15 * time.Second
	app.Server().IdleTimeout = 120 * time.Second
	// Do not sleep before stop, and do not wait for open SSE streams on exit.
	// (GraceTimeout==0 would use context.Background and hang until all conns end.)
	app.Server().WaitBeforeShutdown = 0
	app.Server().GraceTimeout = time.Millisecond

	static, err := fs.Sub(staticFS, "static")
	if err != nil {
		panic("web: static fs: " + err.Error())
	}

	mux := http.NewServeMux()
	// Public (static + PWA install assets + auth)
	mux.Handle("GET /static/", http.StripPrefix("/static/", cacheStatic(http.FileServer(http.FS(static)))))
	registerPWA(mux)
	s.registerAPI(mux)
	s.registerUserMCP(mux)
	s.registerUserAPI(mux)
	s.registerWebAPI(mux)
	registerWebApp(mux)
	mux.Handle("GET /login", hime.Handler(s.loginPage))
	mux.Handle("GET /login/token", hime.Handler(s.loginTokenPage))
	mux.Handle("POST /login", hime.Handler(s.loginWithToken))
	// {provider} matches exactly one segment, so /auth/discord/callback cannot
	// be swallowed by /auth/{provider}; an unknown key 404s in the handler.
	mux.Handle("GET /auth/{provider}", hime.Handler(s.oauthStart))
	mux.Handle("GET /auth/{provider}/callback", hime.Handler(s.oauthCallback))
	mux.Handle("POST /logout", hime.Handler(s.logout))
	// Linking a login is a browser round trip through the provider, so it stays a
	// form post here and not a call on the JSON API.
	//
	// Starting a link is a POST under requireAccount (session + CSRF), because it
	// ends in an irreversible merge of two identities: as a GET, one cross-site
	// click completed the whole flow through SameSite=Lax cookies and a silent
	// provider re-authorization. The callback stays public — the provider
	// redirects to it — and re-checks the session against the one baked into the
	// state cookie.
	mux.Handle("POST /account/link", s.requireAccount(hime.Handler(s.postAccountLink)))
	mux.Handle("POST /account/unlink", s.requireAccount(hime.Handler(s.postAccountUnlink)))
	mux.Handle("GET /events", s.requireAuth(http.HandlerFunc(s.sse)))

	app.Handler(mux)
	s.app = app
	return s
}

// App returns the underlying hime app (for ListenAndServe / ServeHTTP).
func (s *Server) App() *hime.App { return s.app }

// Handler returns the HTTP handler for tests (hime app implements ServeHTTP).
func (s *Server) Handler() http.Handler { return s.app }

// ListenAndServe starts the web UI on the configured address.
func (s *Server) ListenAndServe() error {
	return s.app.ListenAndServe()
}

// Shutdown stops the HTTP server.
func (s *Server) Shutdown() error {
	s.stopping.Store(true)
	s.repoJobs.stop()
	return s.app.Shutdown()
}

var webNamedRoutes = hime.Routes{
	"login":       "/login",
	"login.token": "/login/token",
}

var (
	webAppOnce  sync.Once
	webAppProto *hime.App
)

// cloneWebApp returns a hime app with the template already parsed. web.New runs
// once per test server.
func cloneWebApp() *hime.App {
	webAppOnce.Do(func() {
		proto := hime.New()
		proto.Routes(webNamedRoutes)
		tp := proto.Template()
		tp.FS(templateFS)
		tp.Dir("templates")
		tp.Root("login")
		tp.ParseFiles("login", "login.tmpl")
		webAppProto = proto
	})
	return webAppProto.Clone()
}

// Deploys exposes the engine (main.go stops it on shutdown; tests seed it).
func (s *Server) Deploys() *deploy.Engine { return s.deploys }
