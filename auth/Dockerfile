# geass-auth: sign-up and sign-in for hosted Geass. `make build-geass` builds it and embeds it in the installer.
# npm runs on the build machine: the packages are JavaScript only, and the last stage only copies them.
FROM --platform=$BUILDPLATFORM node:22-slim AS deps
WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci --omit=dev

FROM gcr.io/distroless/nodejs22-debian12:nonroot
WORKDIR /app
COPY --from=deps /app/node_modules node_modules
COPY package.json ./
COPY src src
USER 65532:65532
EXPOSE 3000
CMD ["src/server.js"]
