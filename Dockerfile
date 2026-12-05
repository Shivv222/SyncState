# 1. Go: the sync server and the shared engine compiled to WebAssembly.
FROM golang:1.25-alpine AS go
WORKDIR /src
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/server ./cmd/server \
 && GOOS=js GOARCH=wasm go build -trimpath -ldflags="-s -w" -o /out/engine.wasm ./cmd/wasm \
 && cp "$(go env GOROOT)/lib/wasm/wasm_exec.js" /out/wasm_exec.js

# 2. Web: the React app, with the engine bundled for offline use.
FROM node:20-alpine AS web
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci --ignore-scripts
COPY web/ ./
COPY --from=go /out/engine.wasm /out/wasm_exec.js ./public/
RUN npm run build

# 3. Runtime: one static binary serving the API, the WebSocket and the app.
FROM gcr.io/distroless/static-debian12
COPY --from=go /out/server /server
COPY --from=web /web/dist /app
ENV STATIC_DIR=/app ADDR=:8080
EXPOSE 8080
USER nonroot
ENTRYPOINT ["/server"]
