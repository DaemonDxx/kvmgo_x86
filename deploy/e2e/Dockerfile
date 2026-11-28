FROM node:22-bookworm-slim

WORKDIR /e2e
RUN npm install --no-audit --no-fund --save-exact playwright@1.56.1 \
    && npx playwright install --with-deps --only-shell chromium \
    && rm -rf /var/lib/apt/lists/*

COPY deploy/e2e/browser.mjs ./
CMD ["node", "browser.mjs"]
