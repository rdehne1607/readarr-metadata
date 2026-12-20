#!/bin/sh
set -eu
revision=a2939b625d91389d3f0a3e58cbc3bfa7ebb8390a
work=$(mktemp -d)
source=${SOURCE_DIR:-"$work/src"}
if [ ! -d "$source/.git" ]; then
  git clone https://github.com/blampe/rreading-glasses.git "$source"
fi
mkdir "$work/image" "$work/tree"
git -C "$source" archive --format=tar.gz "$revision" >"$work/image/source.tar.gz"
tar xzf "$work/image/source.tar.gz" -C "$work/tree"
(cd "$work/tree" && CGO_ENABLED=0 go build -buildvcs=false -mod=readonly -trimpath -ldflags='-s -w' -o "$work/image/rggr" ./cmd/rggr)
podman build -f Dockerfile -t "${1:-readarr-metadata}" "$work/image"
