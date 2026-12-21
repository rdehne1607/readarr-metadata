# Bookshelf metadata service

The installed Fedora site builds the Hardcover command from
[rreading-glasses](https://github.com/blampe/rreading-glasses/tree/a2939b625d91389d3f0a3e58cbc3bfa7ebb8390a)
with a confidential OAuth client. Bookshelf supplies the manager and web UI.
The separate command translates its catalog requests to Hardcover GraphQL.

From the repository root with Go 1.26+, Python 3, Git and Podman installed, run

```bash
PROVIDER=hardcover ./build.sh localhost/homelab/bookshelf-metadata:oauth-3
```

The adapter requests ranked works and editions in bulk, paces outgoing
GraphQL fields against the site quota and caches the edition results.
The Hardcover build runs the Go client tests and includes the patched source
under /usr/share/doc/readarr-metadata. The default build without PROVIDER is
the historical Goodreads image for other profiles. The Fedora profile uses
only the OAuth build. Never set HARDCOVER_AUTH or embed keys in the image.

Provide POSTGRES_HOST, POSTGRES_DATABASE, POSTGRES_USER and POSTGRES_PASSWORD
for an independent Hardcover cache. The single replica stores the renewable
grant in homelab_hardcover_oauth. Protect the database and backups as secrets.
Mount client-id and client-secret under /run/hardcover and set HARDCOVER_REDIRECT_URI
to the exact HTTPS callback. Only the manager needs port 8788. Only private
Traefik needs 8790. Register your own callback with Hardcover. Keep client credentials outside the image.
