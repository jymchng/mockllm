# MockLLM multi-stage build: static binary, minimal runtime, non-root.
FROM golang:1.26-alpine AS build

WORKDIR /src
ENV CGO_ENABLED=0 GOFLAGS=-trimpath

COPY go.mod go.sum ./
RUN go mod download

COPY . .
ARG VERSION=docker
RUN go build -ldflags="-s -w -X main.version=${VERSION}" -o /out/mockllm ./cmd/mockllm

FROM alpine:3.23

RUN adduser -D -H -u 10001 mockllm && \
    mkdir -p /app/data && chown mockllm /app/data

COPY --from=build /out/mockllm /usr/local/bin/mockllm
COPY configs/ /app/configs/

USER mockllm
WORKDIR /app

EXPOSE 8080
VOLUME ["/app/data"]

HEALTHCHECK --interval=10s --timeout=3s --start-period=5s --retries=3 \
  CMD wget -qO- http://127.0.0.1:8080/health || exit 1

ENTRYPOINT ["mockllm", "serve"]
CMD ["--config", "configs/config.yaml"]
