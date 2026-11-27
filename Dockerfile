# The site in one image: the programs of this repository and go-pmtiles, the
# tool geosetup uses to cut the map of the city out of the Protomaps basemap.
# There is no data in the image. The data folder is a volume, and geosetup
# fills it: about 9 GB for the whole of Brazil, about a fifth of that for the
# South, which is what it fetches when not told otherwise.
#
#   docker build -t portfolio-geo .
#   docker run --rm -v "$PWD/data/geo:/data" portfolio-geo geosetup -data /data
#   docker run --rm -v "$PWD/data/geo:/data" -p 8080:8080 portfolio-geo
#
# compose.yaml does the same in one command. Nothing here needs BuildKit: the
# older builder, which is what some distributions still install, builds it too.

FROM golang:1 AS build

# go-pmtiles first. This layer changes only when the version does, so it is
# built once and reused while the code of the site changes. CGO off makes
# programs that need nothing from the system they run on.
ARG PMTILES_VERSION=v1.31.2
RUN CGO_ENABLED=0 go install -trimpath -ldflags="-s -w" github.com/protomaps/go-pmtiles@${PMTILES_VERSION}

WORKDIR /src
COPY go.mod ./
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/ ./cmd/...

# The data folder as it will be in the image: empty.
RUN mkdir /data

# No shell, no package manager: certificates, time zones and a user that is
# not root (number 65532) are all the programs need around them.
FROM gcr.io/distroless/static:nonroot
COPY --from=build /go/bin/go-pmtiles /usr/local/bin/
COPY --from=build /out/ /usr/local/bin/
COPY --from=build --chown=65532:65532 /data /data
VOLUME /data
WORKDIR /data
# 8080 is the site; 8443 is the site over HTTPS, for who starts the server
# with a certificate (see "Over HTTPS" in the README).
EXPOSE 8080 8443
CMD ["geoserver", "-data", "/data", "-addr", ":8080"]
