# syntax=docker/dockerfile:1.7

FROM public.ecr.aws/docker/library/node:22-alpine@sha256:0a7108bf6c7bf5de370ffb1a3ed6be93d405b43ff159f681a8d18c0e2bc2e402 AS web
WORKDIR /src/frontend
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY frontend ./
RUN npm run build

FROM golang:1.26.0-alpine@sha256:d4c4845f5d60c6a974c6000ce58ae079328d03ab7f721a0734277e69905473e5 AS build
RUN apk add --no-cache git openssh-client \
    && install -d -m 0700 /root/.ssh \
    && ssh-keyscan -p 443 ssh.github.com > /root/.ssh/known_hosts \
    && git config --global url."ssh://git@ssh.github.com:443/domainry/".insteadOf "https://github.com/domainry/"
ENV GOPRIVATE=github.com/domainry/* GONOSUMDB=github.com/domainry/*
WORKDIR /src
COPY go.mod go.sum ./
# Local enterprise development normally forwards SSH. Codex/Desktop sessions
# may instead expose an authenticated GitHub token without an SSH identity; the
# optional BuildKit secret is consumed in this layer only and removed from git
# config before the layer is committed.
RUN --mount=type=ssh --mount=type=secret,id=github_token,required=false \
    if [ -s /run/secrets/github_token ]; then \
      git config --global --unset-all url."ssh://git@ssh.github.com:443/domainry/".insteadOf || true; \
      token="$(cat /run/secrets/github_token)"; \
      git config --global url."https://x-access-token:${token}@github.com/domainry/".insteadOf "https://github.com/domainry/"; \
    fi \
    && go mod download \
    && if [ -n "${token:-}" ]; then \
      git config --global --unset-all url."https://x-access-token:${token}@github.com/domainry/".insteadOf; \
    fi
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/domainry-monitoring ./cmd/monitoring-server \
    && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/domainry-oncall-preflight ./cmd/oncall-preflight

FROM alpine:3.22@sha256:5291449c3df73caf6ed85e649dec1b9e818b39a5d8c871e97afc13e9cd5e8fa8
RUN addgroup -S app && adduser -u 10001 -S app -G app
COPY --from=build /out/domainry-monitoring /app/domainry-monitoring
COPY --from=build /out/domainry-oncall-preflight /app/domainry-oncall-preflight
COPY --from=web /src/frontend/dist /app/web
USER app
EXPOSE 8090
ENTRYPOINT ["/app/domainry-monitoring"]
