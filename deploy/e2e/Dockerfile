FROM golang:1.26-bookworm AS vnc-builder

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY internal/ ./internal/
RUN CGO_ENABLED=0 go test -c -tags live -o /out/vnc-live.test ./internal/apps/vnc

FROM node:22-bookworm-slim

WORKDIR /e2e
RUN npm install --no-audit --no-fund --save-exact playwright@1.56.1 \
    && npx playwright install --with-deps --only-shell chromium \
    && rm -rf /var/lib/apt/lists/*

COPY deploy/e2e/browser.mjs deploy/e2e/frame.jpg ./
COPY --from=vnc-builder /out/vnc-live.test ./
CMD ["node", "browser.mjs"]
