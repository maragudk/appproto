FROM caddy:2.11.9@sha256:ba5419d52b77fc3e52d78418342ed27f009d9d36dbae790d12a5dfbbde1b4ab7 AS caddy

# In the image instead of mounted, so that a change to it gives a new image, and then a new container.
COPY Caddyfile /etc/caddy/Caddyfile

FROM node:24.24.0-bookworm-slim@sha256:57701ab7c5e907b8a28c043c4ae5dad66156fc2016bc05602f07d688cf2c0202 AS testnet

WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci --include=dev --no-fund --no-audit --no-update-notifier && npm cache clean --force
COPY start.mjs healthcheck.mjs ./

USER node
CMD ["node", "start.mjs"]
