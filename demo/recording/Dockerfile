# Image that records the demo: VHS plus pgview built from the working tree.
FROM golang:1.25 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
COPY internal ./internal
RUN CGO_ENABLED=0 go build -o /pgview .

FROM ghcr.io/charmbracelet/vhs:v2.0.1
COPY --from=build /pgview /usr/local/bin/pgview

# There is no clipboard in a container. pgview uses wl-copy when it exists.
RUN printf '#!/bin/sh\ncat >/dev/null\n' > /usr/local/bin/wl-copy \
    && chmod +x /usr/local/bin/wl-copy

ENV HOME=/home/demo
RUN mkdir -p "$HOME" \
    && pgview add-connection --name demo --host localhost --port 5433 \
         --user postgres --dbname demodb --sslmode disable \
    && pgview add-connection --name staging --host staging-db.example.com \
         --user app --dbname shop --query-timeout 30s \
    && pgview add-connection --name production --host db.example.com \
         --user readonly --dbname shop --sslmode verify-full --query-timeout 10s

COPY demo/recording/demo.tape ./
COPY demo/recording/scenes ./scenes
CMD ["demo.tape"]
