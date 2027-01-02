# Docker

On a laptop or a single server, the program itself is simpler, for example with [launchd](macos-service.md). Agents need your code, your logins, and your tools, and a container has none of them.

```bash
docker build -t grokwork .
```

The image holds only the `grokwork` program, with the web app in it. It has **no** `git`, `gh`, agent (`grok`, `claude`, `agy`), or shell, so it cannot run work by itself. Programs from a Mac do not run in it either, because it is Linux. Make an image of your own that has them:

```dockerfile
FROM debian:12
RUN apt-get update && apt-get install -y ca-certificates git openssh-client && rm -rf /var/lib/apt/lists/*
# Add gh, at least one agent, and what your checks and deploys need, such as Go or Bun.
RUN useradd -m grokwork
COPY --from=grokwork /grokwork /usr/local/bin/grokwork
USER grokwork
ENV GROK_WORK_CONFIG=/config/config.json
CMD ["grokwork"]
```

```bash
docker build -t my-grokwork -f my.Dockerfile .
```

```bash
docker run -d --name grokwork \
  -v /srv/grokwork:/config \
  -v /srv/code:/srv/code \
  -v /srv/grokwork-home:/home/grokwork \
  -p 8787:8787 \
  my-grokwork
```

- **Mount the folder of `config.json`, not the file**, and let the container's user write to it (id 1000 in this example, for the three folders). Settings that you change in the app are saved there, and the `data` folder next to it holds sessions, worktrees, and logs. Without the mount they are gone with the container.
- **The home folder** holds the logins of `gh`, `git`, and the agents. Sign in once inside the container, with `docker exec -it grokwork gh auth login` and the same for the agent.
- **Project paths** in `config.json` are paths inside the container.
- **Login** is on by default, so set it up first: [login.md](login.md).
- Do not turn login off with a published port: everyone who reaches it is then an admin.
