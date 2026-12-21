#!/bin/sh
set -eu
revision=a2939b625d91389d3f0a3e58cbc3bfa7ebb8390a
case "${PROVIDER:-goodreads}" in
  goodreads) command_name=rggr; dockerfile=Dockerfile; tag=readarr-metadata ;;
  hardcover) command_name=rghc; dockerfile=Dockerfile.hardcover; tag=readarr-metadata:hardcover ;;
  *) echo "PROVIDER must be goodreads or hardcover" >&2; exit 2 ;;
esac
work=$(mktemp -d)
source=${SOURCE_DIR:-"$work/src"}
if [ ! -d "$source/.git" ]; then
  git clone https://github.com/blampe/rreading-glasses.git "$source"
fi
mkdir "$work/image" "$work/tree"
git -C "$source" archive --format=tar.gz "$revision" >"$work/image/source.tar.gz"
tar xzf "$work/image/source.tar.gz" -C "$work/tree"
if [ "$command_name" = rghc ]; then
  helper="$PWD/oauth/prepare.py"
  (cd "$work/tree" && python3 "$helper" && gofmt -w cmd/rghc/*.go internal/hardcover.go internal/search.go && go test -mod=readonly ./cmd/rghc)
  tar czf "$work/image/source.tar.gz" -C "$work/tree" .
fi
(cd "$work/tree" && CGO_ENABLED=0 go build -buildvcs=false -mod=readonly -trimpath -ldflags='-s -w' -o "$work/image/$command_name" "./cmd/$command_name")
podman build -f "$dockerfile" -t "${1:-$tag}" "$work/image"
