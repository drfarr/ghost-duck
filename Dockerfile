# Relay server image. Small, runs as non-root, listens on $PORT or 7777.
FROM golang:1.23-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /ghost-duck .

FROM alpine:3.20
RUN adduser -D -H duck
COPY --from=build /ghost-duck /usr/local/bin/ghost-duck
USER duck
EXPOSE 7777
HEALTHCHECK --interval=30s --timeout=3s CMD wget -qO- http://127.0.0.1:${PORT:-7777}/healthz || exit 1
ENTRYPOINT ["ghost-duck"]
CMD ["serve"]
