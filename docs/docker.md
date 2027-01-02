# Docker

```bash
docker build -t grokwork .
```

The image is a distroless binary of `grokwork` (the web UI, and the Discord bot if you use one). It does **not** include `grok`, `git`, or `gh` — mount those (and auth, config, project trees) at runtime:

```bash
docker run --rm \
  -v "$PWD/config.json:/config/config.json:ro" \
  -v "$HOME/.grok:/home/nonroot/.grok" \
  -v /path/to/your/code:/path/to/your/code \
  -v "$(which grok):/usr/local/bin/grok:ro" \
  -e GROK_WORK_CONFIG=/config/config.json \
  -e HOME=/home/nonroot \
  -p 8787:8787 \
  grokwork
```

Project paths in `config.json` must match paths **inside** the container. Set `"grokBin": "/usr/local/bin/grok"` if needed. For day-to-day use on a laptop, the host binary (or launchd) is simpler than Docker.
