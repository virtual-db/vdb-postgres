# vdb-postgres: the environment image, built from source. No published image of
# VDB is an input.
#
#   plugins-src  vdb-postgres-plugins at PLUGINS_REF. From a local checkout:
#                  docker build --build-context plugins-src=../vdb-postgres-plugins .
#   postgres     PostgreSQL built from its source, with the extensions of PostgreSQL
#                itself, pgvector and PostGIS
#   plugin       vdb.so and vdb_login.so built into that tree
#   go           the vdb-postgres program, with vdb-core and the engine at the
#                versions go.mod requires
#   runtime      the image that is published (default)
#
# While the plug-in repository is private, fetching it needs a token that can
# read it: --secret id=GIT_AUTH_TOKEN,env=GIT_AUTH_TOKEN

# Debian trixie, as the official postgres images: the same C library orders
# texts the same way, so VDB can use a Source's indexes on texts.
ARG BASE=debian:trixie-slim
ARG PLUGINS_REF=v0.1.0-alpha.10

FROM scratch AS plugins-src
ARG PLUGINS_REF
ADD --keep-git-dir=false https://github.com/virtual-db/vdb-postgres-plugins.git#${PLUGINS_REF} /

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
# The license texts of what was built here, for the image to carry.
RUN mkdir -p /out/licenses/postgresql /out/licenses/pgvector /out/licenses/postgis \
    && cp /src/postgres/COPYRIGHT /out/licenses/postgresql/ \
    && cp /src/pgvector/LICENSE /out/licenses/pgvector/ \
    && cp /src/postgis/COPYING /src/postgis/LICENSE.TXT /out/licenses/postgis/ \
    && cd /src/postgis && cp --parents deps/ryu/LICENSE* deps/uthash/LICENSE* deps/wagyu/LICENSE* /out/licenses/postgis/

FROM postgres AS plugin
COPY --from=plugins-src / /src/vdb/
RUN PGBIN=/usr/local/pgsql/bin /src/vdb/build/plugin.sh

FROM golang:1.27.4 AS go
WORKDIR /build/vdb-postgres
COPY go.mod go.sum ./
RUN go mod download
COPY main.go keeper.go ./
COPY internal/ internal/
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /vdb-postgres .
# The licenses of Go and of every module built into the program.
RUN mkdir -p /out/licenses/go && cp "$(go env GOROOT)/LICENSE" /out/licenses/go/LICENSE \
    && go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Dir}}{{end}}{{end}}' . | sort -u \
       | while read -r path dir; do \
           mkdir -p "/out/licenses/go/$path" \
           && find "$dir" -maxdepth 1 -type f \( -iname 'LICENSE*' -o -iname 'COPYING*' -o -iname 'NOTICE*' \) \
                -exec cp {} "/out/licenses/go/$path/" \; ; \
         done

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
# Every license that asks to travel with the program, and the offer of the source
# of what is under the GPL and LGPL.
COPY --from=postgres /out/licenses/ /usr/share/vdb/licenses/
COPY --from=go /out/licenses/ /usr/share/vdb/licenses/
COPY LICENSE.md docs/source-offer.md /usr/share/vdb/licenses/
RUN mkdir -p /var/lib/vdb/data /var/lib/vdb/plugins /run/vdb /etc/vdb \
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
