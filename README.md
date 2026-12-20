# Readarr metadata server

Build with `./build.sh` using Go 1.26 or newer, Git and Podman. This packages
the Goodreads implementation of [rreading-glasses](https://github.com/blampe/rreading-glasses/tree/a2939b625d91389d3f0a3e58cbc3bfa7ebb8390a)
with the matching GPL source and license under /usr/share/doc/readarr-metadata.
The pinned build uses the rggr command.

Set POSTGRES_HOST, POSTGRES_DATABASE, POSTGRES_USER and POSTGRES_PASSWORD
using a private PostgreSQL database. HTTP listens on 8788. Point Readarr's
READARR_METADATA_URL at this service. Allow outbound HTTPS for metadata
lookups. Do not publish the service directly on the internet.
