# Keep it running on a Mac (launchd)

User agent that starts on login, restarts on crash, and keeps the process in the background. Label used below: `com.acoshift.grokwork` — change it if you prefer another reverse-DNS name (plist filename, `Label`, and every `launchctl` command must match).

## 1. Build and prepare

```bash
cd /path/to/grokwork
./build.sh
mkdir -p data
```

## 2. Install the plist (does not start)

Write `~/Library/LaunchAgents/com.acoshift.grokwork.plist` (adjust absolute paths, `HOME`, and `PATH` so that `grok`, `claude`, `agy`, `gh`, `git`, and what your checks need are found under launchd — it does **not** load your shell profile):

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>com.acoshift.grokwork</string>
  <key>ProgramArguments</key>
  <array>
    <string>/path/to/grokwork/grokwork</string>
  </array>
  <key>WorkingDirectory</key>
  <string>/path/to/grokwork</string>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <true/>
  <key>StandardOutPath</key>
  <string>/path/to/grokwork/data/stdout.log</string>
  <key>StandardErrorPath</key>
  <string>/path/to/grokwork/data/stderr.log</string>
  <key>EnvironmentVariables</key>
  <dict>
    <key>HOME</key>
    <string>/Users/YOU</string>
    <key>PATH</key>
    <string>/Users/YOU/.grok/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin</string>
  </dict>
</dict>
</plist>
```

Do not add `ProcessType` with `Background`: macOS then keeps grokwork and everything it starts (agents, checks, deploys) on the efficiency cores, and builds can take 5 times as long. Without it, they still have a lower priority than your desktop apps.

```bash
plutil -lint ~/Library/LaunchAgents/com.acoshift.grokwork.plist
```

Copying the file into `~/Library/LaunchAgents/` only installs it for this session until you bootstrap. On the next login, launchd loads agents in that directory automatically (`RunAtLoad` starts the binary).

## 3. Start / stop / restart

```bash
# Start (loads the job; RunAtLoad starts the binary immediately)
launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/com.acoshift.grokwork.plist

# Stop (unload job; process exits)
launchctl bootout gui/$(id -u)/com.acoshift.grokwork

# Restart after rebuilding the binary (keeps the same installed plist).
# kickstart alone is not enough: replacing the binary changes its cdhash,
# launchd SIGKILLs the new image (exit 78, Launch Constraint Violation),
# and the repair stays stuck on the old registration. bootout + bootstrap
# pins the constraint to this build.
./build.sh
launchctl bootout gui/$(id -u)/com.acoshift.grokwork
launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/com.acoshift.grokwork.plist
launchctl enable gui/$(id -u)/com.acoshift.grokwork
launchctl kickstart gui/$(id -u)/com.acoshift.grokwork
```

A build overwrites the file on disk but does not replace the running process. Re-register the job after every rebuild.

`bootout` on a job that is not loaded prints “No such process”; that is fine. If `bootstrap` fails with “service already loaded”, bootout first, then bootstrap again.

## 4. Status and logs

```bash
launchctl print gui/$(id -u)/com.acoshift.grokwork
tail -f data/stdout.log data/stderr.log
```

## 5. Uninstall

```bash
# Stop if running, then remove the plist
launchctl bootout gui/$(id -u)/com.acoshift.grokwork 2>/dev/null || true
rm -f ~/Library/LaunchAgents/com.acoshift.grokwork.plist
```

## Notes

- Prefer modern `bootstrap` / `bootout` / `kickstart` over legacy `launchctl load` / `unload`.
- `WorkingDirectory` must be the repo root so relative `config.json` and `data/` resolve correctly (or set `GROK_WORK_CONFIG` in `EnvironmentVariables`).
- Process logs (`data/stdout.log`, `data/stderr.log`) are trimmed in place daily to the last `logTailLines` lines (default 100000; `0` disables). Truncation is in-place so launchd’s still-open FDs keep writing to the same file.
- Do not put secrets in the plist; keep tokens in `config.json` (gitignored) or env vars you inject carefully.
