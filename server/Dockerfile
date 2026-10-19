# Build: docker build -f server/Dockerfile -t neighbor-api .   (run from the repo root)
FROM golang:1.24-alpine AS build
WORKDIR /src
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/neighbor-api ./cmd/api

FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata && adduser -D -u 10001 app
WORKDIR /app
COPY --from=build /out/neighbor-api /app/neighbor-api
COPY web/ /app/web/
RUN mkdir -p /app/uploads && chown app /app/uploads
USER app
ENV ADDR=:8080 WEB_DIR=/app/web UPLOAD_DIR=/app/uploads
EXPOSE 8080
HEALTHCHECK --interval=15s --timeout=3s --retries=3 CMD wget -qO- http://127.0.0.1:8080/healthz || exit 1
ENTRYPOINT ["/app/neighbor-api"]
