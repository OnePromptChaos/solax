FROM alpine:3.22.0

ARG TARGETARCH=arm64

COPY dist/solax-linux-${TARGETARCH} /usr/local/bin/solax
COPY docker-entrypoint.sh /usr/local/bin/docker-entrypoint.sh

RUN chmod 0755 /usr/local/bin/solax /usr/local/bin/docker-entrypoint.sh \
  && adduser -D -u 1000 solax \
  && mkdir -p /data \
  && chown -R solax:solax /data

USER solax
WORKDIR /data
ENV SOLAX_LANG=zh-Hans

EXPOSE 8740

ENTRYPOINT ["/usr/local/bin/docker-entrypoint.sh"]
