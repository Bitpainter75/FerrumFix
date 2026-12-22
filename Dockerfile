# Plugin FerrumFix für FerrumNix. Bauen aus der Wurzel des Repositorys:
#   docker build -t ghcr.io/bitpainter75/ferrumfix .
FROM --platform=$BUILDPLATFORM docker.io/library/golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
COPY sevenguard sevenguard
COPY ui ui
ARG VERSION=0.1.0
ARG TARGETOS=linux
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/ferrumfix .

# su-exec: das Plugin läuft als PUID:PGID (entrypoint.sh), nie als root. tzdata: TZ wirkt.
# ca-certificates: Downloads über https. ffmpeg (unverändertes Paket von Alpine, eigenes Programm):
# führt bei Video-Downloads Bild und Ton zusammen. yt-dlp ist bewusst nicht im Abbild; der
# Administrator legt es selbst nach /data/tools (siehe tools.go).
FROM docker.io/library/alpine:3.25
RUN apk add --no-cache su-exec tzdata ca-certificates ffmpeg && mkdir -p /data /downloads
COPY --from=build /out/ferrumfix /usr/local/bin/ferrumfix
COPY entrypoint.sh /entrypoint.sh
ENV PUID=1000 PGID=1000 FERRUMFIX_DATA=/data FERRUMFIX_DOWNLOADS=/downloads FERRUMFIX_LISTEN=:8080 FERRUMNIX_URL=http://ferrumnix:8080
VOLUME ["/data", "/downloads"]
EXPOSE 8080
LABEL org.opencontainers.image.title="FerrumFix" org.opencontainers.image.licenses="AGPL-3.0-or-later" org.opencontainers.image.source="https://github.com/Bitpainter75/FerrumFix"
ENTRYPOINT ["/entrypoint.sh", "/usr/local/bin/ferrumfix"]
