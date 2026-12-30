#!/usr/bin/env bash
# Builds the release archives for one version into dist/<version>/.
#
#   ./releasedist.sh v0.1.0-alpha.2
#
# Makes ram-cacher-<version>-linux-{amd64,arm64}.tar.gz (binary, mem-watcher.sh, README.md,
# LICENSE) and SHA256SUMS. Refuses to overwrite a version that has already been built.
set -euo pipefail

if [ $# -ne 1 ]; then
  echo "usage: $0 <version tag>   e.g. $0 v0.1.0-alpha.2" >&2
  exit 1
fi
version=$1

# tags look like v1.2.3 or v1.2.3-something
if ! [[ $version =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]]; then
  echo "error: '$version' doesn't look like a version tag (e.g. v0.1.0-alpha.2)" >&2
  exit 1
fi

root=$(cd "$(dirname "$0")" && pwd)
out=$root/dist/$version

if [ -e "$out" ]; then
  echo "error: $out already exists; delete it first to rebuild $version" >&2
  exit 1
fi
mkdir -p "$out"
# if anything below fails, remove the half-built folder so the version can be rebuilt
trap 'echo "build failed; removing $out" >&2; rm -rf "$out"' ERR

cd "$root"
for arch in amd64 arm64; do
  CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -trimpath -ldflags="-s -w" -o "$out/ram-cacher" .
  tar -czf "$out/ram-cacher-$version-linux-$arch.tar.gz" -C "$out" ram-cacher -C "$root" mem-watcher.sh README.md LICENSE
  rm "$out/ram-cacher"
done
(cd "$out" && sha256sum *.tar.gz > SHA256SUMS)

echo "built $version in dist/$version:"
ls -1 "$out"
