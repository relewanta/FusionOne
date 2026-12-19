# Этап 1: Сборка Vue
FROM node:26.15.0-alpine@sha256:86e5f875d14818ce8131f24a3e8936c20694140045b8f03b645e60534852424e AS builder
ENV NODE_OPTIONS=--max-old-space-size=384
WORKDIR /app
COPY package*.json ./
RUN --mount=type=secret,id=build_ca \
    if [ -r /run/secrets/build_ca ]; then export NODE_EXTRA_CA_CERTS=/run/secrets/build_ca; fi; npm ci --ignore-scripts
COPY . .
RUN npm run build && npm run test:pwa

# Этап 2: Полноценный Nginx веб-сервер
FROM nginx:stable-alpine3.24@sha256:8eb04fe3b385090e9aa02961f77398ad09b6bf33ab07f6669a5bb7acce22c0d3
# Apply vendor fixes to existing runtime libraries (including Expat findings).
RUN --mount=type=secret,id=build_ca \
    if [ -r /run/secrets/build_ca ]; then export SSL_CERT_FILE=/run/secrets/build_ca; fi; \
    apk add --no-cache --upgrade busybox busybox-binsh ssl_client brotli-libs curl libcurl libexpat libxslt 'libcrypto3>=3.5.10-r0' 'libssl3>=3.5.10-r0' 'libxml2>=2.13.9-r5' 'nginx>=1.30.8-r0'
# The entrypoint renders only conf.d; master PID/cache stay writable as nginx.
RUN rm /etc/nginx/conf.d/default.conf \
    && sed -i -E 's@^[[:space:]]*pid[[:space:]].*;@pid /tmp/nginx.pid;@' /etc/nginx/nginx.conf \
    && grep -q '^pid /tmp/nginx.pid;' /etc/nginx/nginx.conf \
    && test "$(id -u nginx)" = 101 \
    && chown -R nginx:nginx /etc/nginx/conf.d /var/cache/nginx
ENV FRONTEND_TRUSTED_PROXY_CIDR=172.30.247.1/32
COPY nginx.conf /etc/nginx/templates/default.conf.template
COPY --from=builder /app/dist /usr/share/nginx/html
RUN chmod -R a+rX /usr/share/nginx/html

USER nginx

EXPOSE 8080
CMD ["nginx", "-g", "daemon off;"]
