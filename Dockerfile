# One image for everything we run. Build it from the top folder of the repo.
FROM node:22-alpine AS web
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /web/dist ./web/dist
RUN CGO_ENABLED=0 go build -o /out/ ./cmd/app ./cmd/bank

# The crash page starts its own PostgreSQL, so we need the program here too. The
# real database runs in a container of its own.
FROM postgres:16
COPY --from=build /out/ /usr/local/bin/
RUN mkdir /data && chown postgres:postgres /data
USER postgres
ENTRYPOINT []
CMD ["app"]
