#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

os_name=${1:?target OS}
arch=${2:?target architecture}
out=${3:?workspace-local output}
version=${ECHOCAST_VERSION:-1.0.0}
: "${ECHOCAST_BUILD_TIME:?use the same timestamp as the Vite build}"
case "$version" in
    *[!0-9.]*|'') printf 'Expected a numeric release version\n' >&2; exit 2 ;;
esac
case "$os_name/$arch" in
    darwin/arm64|darwin/amd64|windows/amd64|linux/amd64) ;;
    *) printf 'Unsupported release target\n' >&2; exit 2 ;;
esac
root=$(pwd -P)
out=$(python3 -c 'import pathlib,sys; print(pathlib.Path(sys.argv[1]).resolve())' "$out")
case "$out" in "$root"/*) ;; *) printf 'Output must be inside EchoCast\n' >&2; exit 2 ;; esac
mkdir -p "$out"
work=$(mktemp -d "$out/.pack-XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
export TMPDIR="$work/tmp"
mkdir -p "$TMPDIR"
ld="-s -w -X echocast/internal/buildinfo.Version=$version -X echocast/internal/buildinfo.BuildTime=$ECHOCAST_BUILD_TIME"
if [[ -n "${ECHOCAST_RELEASE_PUBLIC_KEY:-}" ]]; then
    ld="$ld -X echocast/internal/updater.PublicKey=$ECHOCAST_RELEASE_PUBLIC_KEY"
fi
extension=''
tags=(-tags release)
if [[ "$os_name" == windows ]]; then extension='.exe'; fi
if [[ "$os_name" == linux ]]; then tags=(-tags desktop); fi
CGO_ENABLED=0 GOOS="$os_name" GOARCH="$arch" go build -trimpath "${tags[@]}" -ldflags "$ld" \
    -o "$out/echocast-update-$os_name-$arch$extension" ./cmd/echocast
case "$os_name" in
    darwin)
        swift_arch="$arch"
        if [[ "$arch" == amd64 ]]; then swift_arch=x86_64; fi
        app="$work/EchoCast.app"
        mkdir -p "$app/Contents/MacOS" "$app/Contents/Helpers" "$app/Contents/Resources"
        cp "$out/echocast-update-$os_name-$arch" "$app/Contents/MacOS/echocast"
        cp LICENSE "$app/Contents/Resources/LICENSE"
        sed "s/__VERSION__/$version/g" packaging/macos/Info.plist > "$app/Contents/Info.plist"
        swiftc -O -module-cache-path "$work/swift" -target "$swift_arch-apple-macos13.0" \
            packaging/macos/Launcher.swift -o "$app/Contents/MacOS/Launcher"
        swiftc -O -module-cache-path "$work/swift" -target "$swift_arch-apple-macos13.0" \
            packaging/macos/Tray.swift -o "$app/Contents/Helpers/EchoCastTray"
        plutil -lint "$app/Contents/Info.plist"
        hdiutil create -quiet -ov -fs HFS+ -format UDZO -volname 'EchoCast' -srcfolder "$app" \
            "$out/EchoCast-$version-macOS-$arch.dmg"
        ;;
    windows)
        cp "$out/echocast-update-$os_name-$arch.exe" "$out/EchoCast-$version-Windows-$arch.exe"
        cp "$out/echocast-update-$os_name-$arch.exe" "$work/EchoCast.exe"
        cp packaging/windows/EchoCastTray.ps1 LICENSE README.md "$work/"
        (cd "$work" && zip -q "$out/EchoCast-$version-Windows-$arch.zip" EchoCast.exe EchoCastTray.ps1 LICENSE README.md)
        ;;
    linux)
        cp "$out/echocast-update-$os_name-$arch" "$work/echocast"
        cp LICENSE README.md "$work/"
        tar -C "$work" -czf "$out/EchoCast-$version-Linux-$arch.tar.gz" echocast LICENSE README.md
        ;;
esac
