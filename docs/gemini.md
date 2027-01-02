# Gemini models

Models named `gemini-…` run on Google's Antigravity CLI, `agy`. Grok Work keeps no Gemini key and has no plan setting: it runs the CLI with whatever account and billing you set up for it on the host.

1. Install `agy`, then sign in as the OS user that runs Grok Work: `agy login` (`agy login --no-browser` over SSH). `agy login --status` shows the result. Settings → Agent and models says so too when nobody is signed in, while a Gemini model is on.

   **Signed in over SSH on macOS?** The CLI then keeps the sign-in in a file, because the Keychain is locked there, but a service in your login session looks only in the Keychain and finds nobody signed in. Either run `agy login` again in a terminal on the Mac itself, or give Grok Work `AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1` (under launchd, in the plist's `EnvironmentVariables`) and restart it. To check: `AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1 agy login --status`.
2. To pay by use instead, set up the CLI with a Gemini API key (`"modelProvider": "gemini"` in `~/.gemini/antigravity-cli/settings.json`) or Google Cloud (`AGY_ADC_AUTH=true`), and give Grok Work the variables they need. `GEMINI_API_KEY` and `AGY_ADC_AUTH` reach `agy` only, and with `AGY_ADC_AUTH` so do `GOOGLE_APPLICATION_CREDENTIALS` and `GOOGLE_CLOUD_PROJECT`, `_LOCATION`, and `_QUOTA_PROJECT`.
3. Choose a Gemini model in Settings, or for one session in the start form.

What to know:

- **One account for everyone.** Google's [terms](https://antigravity.google/terms) do not allow sharing one person's plan among several users. For a team, use a plan or a key that covers it.
- **An API key can be read by the agent.** A run that has a shell also has the key in its environment.
- **Repositories with their own Antigravity setup.** `agy` starts hooks, plugins, agents, and MCP servers from a repository's `.agents` folder without asking. Runs that must not change anything (investigate, plan, explain, operate) are therefore refused there. Fix runs are not.
- **No turn limit.** `agy` has none, so `maxTurns` does not apply. `timeoutMs` does.
- **Auto** uses a Gemini model only while `agy usage --json` reports plan limits.
- **Prices** come from Google's pay-as-you-go price page with the button that fetches prices. It has none for the orchestrator models, so enter those by hand.

After an `agy` update, `GROKWORK_TEST_AGY=1 go test ./internal/grokrun -run TestAntigravityLive` checks the installed CLI against a fake Gemini API. It needs no account and costs nothing.
