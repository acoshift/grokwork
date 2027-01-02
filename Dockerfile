FROM oven/bun:1.5.0 AS webapp

WORKDIR /workspace/webapp
COPY webapp/package.json webapp/bun.lock ./
RUN bun install --frozen-lockfile
COPY webapp ./
# The build writes to ../internal/web/app/dist, where the Go binary embeds it.
RUN mkdir -p ../internal/web/app && bun run build

FROM golang:1.27.5 AS build

ENV CGO_ENABLED=0
WORKDIR /workspace
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=webapp /workspace/internal/web/app/dist ./internal/web/app/dist
RUN go build -trimpath -ldflags="-s -w" -o /out/grokwork .

FROM gcr.io/distroless/static-debian12:nonroot

WORKDIR /
COPY --from=build /out/grokwork /grokwork

# Mount at runtime:
#   - /config, writable: config.json (or set GROK_WORK_CONFIG) and its data folder
#   - project trees under paths listed in config
# It has no git, gh, or agent. docs/docker.md says how to add them.
ENV GROK_WORK_CONFIG=/config/config.json

USER nonroot:nonroot
ENTRYPOINT ["/grokwork"]
