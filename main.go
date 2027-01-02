package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/deploy"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/identity"
	"github.com/acoshift/grokwork/internal/sessionstore"
	"github.com/acoshift/grokwork/internal/web"
)

func main() {
	// In-session MCP stdio child: talk to the host UDS bridge, no full boot.
	if len(os.Args) > 1 && os.Args[1] == "agent-mcp-stdio" {
		if err := runAgentMCPStdio(); err != nil {
			fmt.Fprintf(os.Stderr, "agent-mcp-stdio: %v\n", err)
			os.Exit(1)
		}
		return
	}

	boot := time.Now()
	phase := func(name string, start time.Time) {
		log.Printf("startup: phase=%s elapsed=%s total=%s",
			name,
			time.Since(start).Round(time.Millisecond),
			time.Since(boot).Round(time.Millisecond))
	}

	t := time.Now()
	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}
	// Every git this process starts inherits it, and so do agents.
	if v := cfg.GitCeilingValue(os.Getenv(config.GitCeilingEnv)); v != "" {
		if err := os.Setenv(config.GitCeilingEnv, v); err != nil {
			log.Fatalf("set %s: %v", config.GitCeilingEnv, err)
		}
	}
	phase("config", t)

	t = time.Now()
	sessions, err := sessionstore.New(cfg.DataDir)
	if err != nil {
		log.Fatal(err)
	}

	hist, err := history.New(cfg.DataDir)
	if err != nil {
		log.Fatal(err)
	}

	// One store, shared by both surfaces: it decides which account a login is, so
	// two copies over one file would each cache their own map and disagree the
	// moment somebody links. Fatal on error for the same reason identity.New
	// refuses a malformed file — booting with an empty link table silently demotes
	// every linked user to a stranger, and the next link would overwrite the file.
	links, err := identity.New(cfg.DataDir)
	if err != nil {
		log.Fatal(err)
	}
	phase("stores", t)

	t = time.Now()
	b := bot.New(cfg, sessions, hist)
	b.EnsureGrokworkMCPInstall()
	b.SetIdentity(links)
	// Gate claims until RecoverActiveRuns finishes so a crash re-drive cannot
	// race a user (or web) task on the same thread. Browse/read paths stay open.
	b.EnableReadyGate()

	// Single-instance lock under data/runs/.lock (when journal store is available).
	if runs := b.Runs(); runs != nil {
		host, _ := os.Hostname()
		if err := runs.TryLock(os.Getpid(), time.Now(), host); err != nil {
			log.Fatalf("run journal lock: %v\n\nAnother grokwork process may be using this data directory.", err)
		}
	}
	phase("bot", t)

	t = time.Now()
	dg, err := registerDiscord(cfg, b)
	if err != nil {
		log.Fatalf("discord session: %v", err)
	}
	openErr := make(chan error, 1)
	if dg != nil {
		phase("discord_session", t)
		// Open the gateway in parallel with web setup. Discord Open is usually the
		// multi-second stall after restart; the HTTP UI must not wait on it.
		// Recover still runs after Open succeeds so resume can post/heal messages.
		go func() {
			openErr <- dg.Open()
		}()
	}

	t = time.Now()
	addr := cfg.ListenAddr()
	if !cfg.WebAuthEnabled() {
		log.Printf("warn: login is off: everyone who can reach %s is an admin (webAuth.enabled is false in the config)", addr)
	}
	webSrv := web.New(cfg, sessions, hist, b)
	// The agent plane is created in bot.New, before this engine exists.
	// Operate tools read the engine at call time.
	b.SetDeploys(webSrv.Deploys())
	// Reconcile deploy records before the server accepts triggers, so a lane
	// left behind by a crash cannot race a fresh deploy. Nothing is auto-resumed:
	// shell steps are not idempotent, so recovery is an explicit human redeploy.
	webSrv.Deploys().RecoverAtStartup()
	go func() {
		log.Printf("bg: web UI listening on http://%s (dashboard, ship, sessions, worktrees, config)", addr)
		if err := webSrv.ListenAndServe(); err != nil {
			log.Printf("bg: web server stopped: %v", err)
		}
	}()
	phase("web", t)

	if dg != nil {
		t = time.Now()
		if err := <-openErr; err != nil {
			if strings.Contains(err.Error(), "4014") {
				log.Fatalf("open gateway: %v\n\n"+
					"Discord rejected privileged intents.\n"+
					"In https://discord.com/developers/applications → your app → Bot →\n"+
					"Privileged Gateway Intents, enable:\n"+
					"  • MESSAGE CONTENT INTENT\n"+
					"Then restart this process. (Server Members Intent is not required.)\n", err)
			}
			log.Fatalf("open gateway: %v", err)
		}
		phase("discord_open", t)
		defer dg.Close()
	}

	// Recover while ready=false so user claims get ErrNotReady (no double-Grok).
	t = time.Now()
	if err := b.RecoverActiveRuns(context.Background()); err != nil {
		log.Printf("warn: recover active runs: %v", err)
	}
	phase("recover", t)
	b.SetReady(true)
	log.Printf("startup: ready total=%s (active-run recovery done)",
		time.Since(boot).Round(time.Millisecond))

	fmt.Println("Grok Work bridge running. Ctrl+C to stop.")

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	fmt.Println("Shutting down…")

	// Order matters. The web server closes first so a trigger cannot land
	// mid-shutdown; then deploys drain with their own context, because anything
	// placed after the bot's cancel() below would be handed a dead context and
	// force-kill every in-flight step.
	// Web stop is configured for near-instant close (no wait for SSE).
	_ = webSrv.Shutdown()

	depCtx, depCancel := context.WithTimeout(context.Background(), deploy.StopTimeout)
	webSrv.Deploys().Stop(depCtx)
	depCancel()

	stopCtx, cancel := context.WithTimeout(context.Background(), b.ShutdownTimeout())
	b.Stop(stopCtx)
	cancel()
}

// registerDiscord gives the bot its Discord session, which is not open yet. Without a
// token there is none, and the bot works without Discord.
func registerDiscord(cfg *config.Config, b *bot.Bot) (*discordgo.Session, error) {
	if !cfg.DiscordEnabled() {
		log.Print("Discord is off: no bot token (discordToken or DISCORD_BOT_TOKEN)")
		if n := cfg.ChannelCount(); n > 0 {
			log.Printf("warn: the Discord channels in the config (%d) do nothing without a bot token", n)
		}
		return nil, nil
	}
	dg, err := discordgo.New("Bot " + cfg.DiscordToken)
	if err != nil {
		return nil, err
	}
	b.Register(dg)
	dg.LogLevel = discordgo.LogWarning
	return dg, nil
}
