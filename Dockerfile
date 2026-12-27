# vdb-postgres: the environment image, built from source. No published image of
# VDB is an input.
#
#   plugins-src  vdb-postgres-plugins at PLUGINS_REF. From a local checkout:
#                  docker build --build-context plugins-src=../vdb-postgres-plugins .
#   engine-src   empty: the engine version in go.mod is used. From a local checkout:
#                  docker build --build-context engine-src=../vdb-postgres-engine .
#   postgres     PostgreSQL built from its source, with the extensions of PostgreSQL
#                itself, pgvector and PostGIS
#   plugin       vdb.so and vdb_login.so built into that tree
#   go           the vdb-postgres program
#   runtime      the image that is published (default)
#
# While the repositories are private, fetching them needs a token that can read
# them: --secret id=GIT_AUTH_TOKEN,env=GIT_AUTH_TOKEN

# Debian trixie, as the official postgres images: the same C library orders
# texts the same way, so VDB can use a Source's indexes on texts.
ARG BASE=debian:trixie-slim
ARG PLUGINS_REF=d03ebb56adc79521a17ba7837e1c9dc87cd70c56

FROM scratch AS plugins-src
ARG PLUGINS_REF
ADD --keep-git-dir=false https://github.com/virtual-db/vdb-postgres-plugins.git#${PLUGINS_REF} /

FROM scratch AS engine-src

FROM ${BASE} AS toolchain
RUN apt-get update && apt-get install -y --no-install-recommends \
      autoconf automake bison build-essential ca-certificates curl flex libgeos-dev libicu-dev libjson-c-dev \
      liblz4-dev libproj-dev libssl-dev libtool libxml2-dev libxslt1-dev libzstd-dev perl pkg-config uuid-dev \
      xsltproc zlib1g-dev \
    && rm -rf /var/lib/apt/lists/*

# fetch URL SHA256 DIR: a source archive, checked, unpacked into DIR.
RUN printf '%s\n' '#!/bin/sh' 'set -eu' \
      'curl -fsSL --retry 5 -o /tmp/src.tar.gz "$1"' \
      'echo "$2  /tmp/src.tar.gz" | sha256sum -c -' \
      'mkdir -p "$3" && tar xzf /tmp/src.tar.gz -C "$3" --strip-components=1 && rm /tmp/src.tar.gz' \
    > /usr/local/bin/fetch && chmod +x /usr/local/bin/fetch

FROM toolchain AS postgres
RUN fetch https://codeload.github.com/postgres/postgres/tar.gz/refs/tags/REL_18_7 \
      45f3415b3de739c02d44e2f753867f20896412ba7856a145e6865dd96a73e2a4 /src/postgres
WORKDIR /src/postgres
RUN ./configure --prefix=/usr/local/pgsql --with-icu --with-openssl --with-lz4 --with-zstd --with-libxml \
      --with-libxslt --with-uuid=e2fs --without-readline CFLAGS=-O2 \
    && make -s -j"$(nproc)" world-bin && make -s install-world-bin \
    && cd /usr/local/pgsql && rm -f share/extension/dblink* share/extension/postgres_fdw* share/extension/file_fdw* \
         lib/dblink.so lib/postgres_fdw.so lib/file_fdw.so
RUN fetch https://codeload.github.com/pgvector/pgvector/tar.gz/refs/tags/v0.8.2 \
      69f4019389af05dc1c9548deb8628e62878e6e207c03907f2b8af2016472cdaa /src/pgvector \
    && make -s -C /src/pgvector -j"$(nproc)" PG_CONFIG=/usr/local/pgsql/bin/pg_config OPTFLAGS="" \
    && make -s -C /src/pgvector PG_CONFIG=/usr/local/pgsql/bin/pg_config install
RUN fetch https://codeload.github.com/postgis/postgis/tar.gz/refs/tags/3.6.3 \
      3ab7714ff1d0f7944855d21546d24e5f7ecf6b931c72472a2bfa30e188a33093 /src/postgis \
    && cd /src/postgis && ./autogen.sh \
    && ./configure --with-pgconfig=/usr/local/pgsql/bin/pg_config --without-raster --without-protobuf \
    && make -s -j"$(nproc)" && make -s install

FROM postgres AS plugin
COPY --from=plugins-src / /src/vdb/
RUN PGBIN=/usr/local/pgsql/bin /src/vdb/build/plugin.sh

FROM golang:1.27.4 AS go
WORKDIR /src
COPY --from=engine-src / /engine/
COPY go.mod go.sum ./
ENV GOPRIVATE=github.com/virtual-db/*
RUN --mount=type=secret,id=GIT_AUTH_TOKEN \
    if [ -f /engine/go.mod ]; then go mod edit -replace=github.com/virtual-db/vdb-postgres-engine=/engine; fi \
    && if [ -f /run/secrets/GIT_AUTH_TOKEN ]; then \
         git config --global url."https://x-access-token:$(cat /run/secrets/GIT_AUTH_TOKEN)@github.com/".insteadOf https://github.com/; fi \
    && go mod download && rm -f /root/.gitconfig \
    && cp go.mod /tmp/go.mod && cp go.sum /tmp/go.sum
COPY main.go keeper.go ./
COPY internal/ internal/
ARG VERSION=dev
# go.mod is copied back: with a local engine it names that checkout.
RUN cp /tmp/go.mod /tmp/go.sum ./ \
    && CGO_ENABLED=0 go build -mod=mod -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /vdb-postgres .

FROM ${BASE} AS runtime
# The libraries the server and its extensions link to. Their package names carry
# version numbers, which differ between releases.
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates locales-all libssl3t64 liblz4-1 libzstd1 zlib1g \
         libuuid1 libxslt1.1 \
         $(apt-cache search --names-only '^(libicu[0-9]+|libxml2(-[0-9]+)?|libgeos-c1[a-z0-9]*|libproj[0-9]+|libjson-c[0-9]+)$' | cut -d' ' -f1) \
    && rm -rf /var/lib/apt/lists/* \
    && useradd -m -u 10001 -s /usr/sbin/nologin vdb
COPY --from=plugin /usr/local/pgsql /usr/local/pgsql
COPY --from=go /vdb-postgres /usr/local/bin/vdb-postgres
COPY ca/*.pem /tmp/ca/
COPY LICENSE.md /usr/share/vdb/licenses/LICENSE.md
RUN mkdir -p /usr/share/vdb/ca /var/lib/vdb/data /var/lib/vdb/plugins /run/vdb /etc/vdb \
    && cat /etc/ssl/certs/ca-certificates.crt /tmp/ca/*.pem > /usr/share/vdb/ca/bundle.pem && rm -rf /tmp/ca \
    && chown -R vdb /var/lib/vdb /run/vdb && chmod 700 /var/lib/vdb/data \
    && ! ldd /usr/local/pgsql/bin/postgres /usr/local/pgsql/lib/*.so | grep "not found"
ARG PLUGINS_REF
LABEL org.opencontainers.image.title="VDB for Postgres" \
      org.opencontainers.image.description="A PostgreSQL environment over a read-only Source" \
      org.opencontainers.image.licenses="Elastic-2.0 AND PostgreSQL AND GPL-2.0-or-later" \
      net.vdbm.plugins.ref="${PLUGINS_REF}"
USER vdb
EXPOSE 5432
STOPSIGNAL SIGTERM
ENTRYPOINT ["/usr/local/bin/vdb-postgres"]
