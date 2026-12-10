FROM --platform=$BUILDPLATFORM golang:1.27.4-alpine AS build
ARG TARGETOS
ARG TARGETARCH

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-$(go env GOHOSTARCH)} \
  go build -trimpath -ldflags="-s -w" -o /out/solax ./cmd/solax

FROM alpine:3.22.0
COPY --from=build /out/solax /usr/local/bin/solax
COPY docker-entrypoint.sh /usr/local/bin/docker-entrypoint.sh

RUN chmod 0755 /usr/local/bin/solax /usr/local/bin/docker-entrypoint.sh \
  && adduser -D -u 1000 solax \
  && mkdir -p /data \
  && chown solax:solax /data

USER solax
WORKDIR /data
EXPOSE 8740
ENTRYPOINT ["/usr/local/bin/docker-entrypoint.sh"]
