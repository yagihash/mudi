#!/usr/bin/env bash
# Builds the release archives into dist/ (used by the release-build job of tagpr.yml and by the go job of ci.yml on pull requests).
#
# Usage: scripts/build-release-archives.sh <version without v, e.g. 1.2.3> [<ref>]
# <ref> is the Git ref the source tarball is made from (default HEAD; a release passes the tag v<version>).
#
# The source tarball (mudi_<version>_source.tar.gz) is what the tap's formula points at (url and sha256). The sha256 of the
# archive/refs/tags/<tag>.tar.gz that GitHub makes on the fly is not guaranteed to stay the same. The output of `git archive`
# depends only on the commit, and gzip -n puts no time or file name in the header, so the same ref gives the same sha256.
# The top directory is mudi-<version>/.
#
# No cgo: every target is linked statically and cross-built on one machine.
# Each archive holds the LICENSE of mudi and the license texts of what is linked into the binary of that target:
#   - modules: files whose names start with LICENSE, LICENCE, COPYING, NOTICE or PATENTS
#   - the Go standard library: LICENSE and PATENTS of $(go env GOROOT)
# A module without a license file fails the build.
set -euo pipefail

ver="${1:?usage: build-release-archives.sh <version without v> [<ref>]}"
ref="${2:-HEAD}"

goroot="$(go env GOROOT)"

# The official distribution has $GOROOT/LICENSE. Homebrew's Go puts LICENSE one level above libexec (= GOROOT).
go_license=""
for d in "${goroot}" "${goroot}/.."; do
  if [ -f "${d}/LICENSE" ]; then go_license="${d}/LICENSE"; break; fi
done
if [ -z "${go_license}" ]; then
  echo "no LICENSE of Go found under ${goroot}" >&2
  exit 1
fi

rm -rf build dist
mkdir -p dist

for target in linux/amd64 linux/arm64 darwin/arm64; do
  export GOOS="${target%/*}" GOARCH="${target#*/}" CGO_ENABLED=0
  name="mudi_${ver}_${GOOS}_${GOARCH}"
  work="build/${name}"
  mkdir -p "${work}/THIRD_PARTY_LICENSES/go"
  go build -trimpath -ldflags "-s -X main.versionStamp=${ver}" -o "${work}/mudi" ./cmd/mudi
  cp LICENSE "${work}/LICENSE"
  cp "${go_license}" "${work}/THIRD_PARTY_LICENSES/go/LICENSE"
  if [ -f "${goroot}/PATENTS" ]; then cp "${goroot}/PATENTS" "${work}/THIRD_PARTY_LICENSES/go/PATENTS"; fi
  go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}}@{{.Version}} {{.Dir}}{{end}}{{end}}' ./cmd/mudi | sort -u |
    while read -r mod dir; do
      dest="${work}/THIRD_PARTY_LICENSES/${mod}"
      mkdir -p "${dest}"
      found=0
      for f in "${dir}"/*; do
        case "$(basename "$f")" in
          LICENSE* | LICENCE* | COPYING* | NOTICE* | PATENTS*)
            cp "$f" "${dest}/"
            found=1
            ;;
        esac
      done
      if [ "$found" -eq 0 ]; then
        echo "no license file in ${mod}" >&2
        exit 1
      fi
    done
  tar -C build -czf "dist/${name}.tar.gz" "${name}"
done
unset GOOS GOARCH CGO_ENABLED

# The source tarball. Made twice to check that it is reproducible (fails otherwise).
src="dist/mudi_${ver}_source.tar.gz"
git archive --format=tar "--prefix=mudi-${ver}/" "${ref}" | gzip -n > "${src}"
again="$(git archive --format=tar "--prefix=mudi-${ver}/" "${ref}" | gzip -n | sha256sum | cut -d' ' -f1)"
if [ "$(sha256sum "${src}" | cut -d' ' -f1)" != "${again}" ]; then
  echo "the source tarball of ${ref} is not reproducible" >&2
  exit 1
fi

(cd dist && sha256sum ./*.tar.gz > "mudi_${ver}_checksums.txt")
cat dist/*_checksums.txt
