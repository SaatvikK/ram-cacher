mkdir -p dist
for arch in amd64 arm64; do
  CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -trimpath -ldflags="-s -w" -o dist/ram-cacher .
  tar -czf dist/ram-cacher-v0.1.0-alpha.1-linux-$arch.tar.gz -C dist ram-cacher -C .. mem-watcher.sh README.md LICENSE
  rm dist/ram-cacher
done
(cd dist && sha256sum *.tar.gz > SHA256SUMS)