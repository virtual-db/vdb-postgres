# Source offer

This image contains PostGIS, which is under the GNU General Public License, version 2 or later
(`postgis/COPYING`). It also contains libraries under the GNU Lesser General Public License, GEOS among them.

| Component | Source |
|---|---|
| PostGIS 3.6.3, unmodified | `https://codeload.github.com/postgis/postgis/tar.gz/refs/tags/3.6.3`. The SHA-256 and the commands that build it are in the `Dockerfile` of the `vdb-postgres` version this image was built from, at `https://github.com/virtual-db/vdb-postgres` |
| Debian packages, GEOS among them | `https://snapshot.debian.org` |

On request, for three years from the date you received this image, we provide the complete corresponding source
code of the software in this image that is under the GNU GPL or LGPL, on a medium customarily used for software
interchange, for no more than the cost of physically performing the distribution. Write to admin@anqor.net.

## Other licenses in this directory

| File or directory | Covers |
|---|---|
| `LICENSE.md` | VirtualDB, including `vdb.so` and `vdb_login.so` (Elastic License 2.0) |
| `postgresql/` | PostgreSQL (PostgreSQL License) |
| `pgvector/` | pgvector (PostgreSQL License) |
| `postgis/` | PostGIS, and the code bundled with it under other licenses |
| `go/` | The Go runtime and the Go modules built into the `vdb-postgres` program |

The license of each Debian package is in `/usr/share/doc/<package>/copyright`.
