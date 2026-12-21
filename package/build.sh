#!/bin/sh
# Build the mudi-volte release into dist/:
#   mudi-volte_<version>_aarch64_cortex-a53.ipk   OpenWrt package (opkg / LuCI upload)
#   install.sh                                   one-line installer for the router
#   SHA256SUMS
# The daemon comes from scripts/build-static.sh (static musl, AMR-WB linked in),
# and so do mudi-dsi-helper and mudi-diag-helper (dynamic, for the firmware's
# musl); the kernel module mudi_voicemem.ko from scripts/build-kmod.sh. Pass
# MUDI_IMSD_BIN, MUDI_DSI_HELPER_BIN, MUDI_DIAG_HELPER_BIN or MUDI_VOICEMEM_KO
# to package another file. The line on the modem's own voice (voice=builtin)
# needs the last two: a package without them is built only with
# MUDI_NO_BUILTIN=1.
# MUDI_VOLTE_BASE_URL is where install.sh downloads the .ipk from (the release
# page of the hosting).
set -eu

root=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)
pkg=$root/package
ver=$(cat "$pkg/VERSION")
arch=aarch64_cortex-a53
ipk=mudi-volte_${ver}_${arch}.ipk
out=$root/dist
bin=${MUDI_IMSD_BIN:-$root/build/static/mudi-imsd}
helper=${MUDI_DSI_HELPER_BIN:-$root/build/static/mudi-dsi-helper}
diag_helper=${MUDI_DIAG_HELPER_BIN:-$root/build/static/mudi-diag-helper}
kmod=${MUDI_VOICEMEM_KO:-$root/build/static/mudi_voicemem.ko}
base_url=${MUDI_VOLTE_BASE_URL:-https://github.com/xarvel/MudiVoLTE/releases/download/v$ver}
# Reproducible archives: fixed timestamps, owners and order.
epoch=${SOURCE_DATE_EPOCH:-$(date -d "$(stat -c %y "$pkg/VERSION")" +%s)}

[ -x "$bin" ] || {
	echo "no daemon binary at $bin: run scripts/build-static.sh first" >&2
	exit 1
}
case "$(file -b "$bin")" in
*ARM\ aarch64*statically\ linked*) ;;
*)
	echo "$bin is not a static aarch64 binary: $(file -b "$bin")" >&2
	exit 1
	;;
esac
[ -x "$helper" ] || {
	echo "no data call helper at $helper: run scripts/build-static.sh first" >&2
	exit 1
}
# The helper loads the firmware's DSI library: it must start with the
# firmware's loader.
case "$(file -b "$helper")" in
*ARM\ aarch64*dynamically\ linked,\ interpreter\ /lib/ld-musl-aarch64.so.1*) ;;
*)
	echo "$helper is not an aarch64 binary for the firmware's musl: $(file -b "$helper")" >&2
	exit 1
	;;
esac

# Without the module and the diag helper the package installs, and setup with
# voice=builtin then restarts the router into a line whose daemon fails on
# insmod: they are left out only on purpose.
license=PolyForm-Noncommercial-1.0.0
if [ "${MUDI_NO_BUILTIN:-0}" = 1 ]; then
	echo "MUDI_NO_BUILTIN=1: a package without voice=builtin (no mudi-diag-helper, no mudi_voicemem.ko)" >&2
	diag_helper='' kmod=''
else
	[ -f "$kmod" ] || {
		echo "no kernel module at $kmod: run scripts/build-kmod.sh first (or MUDI_NO_BUILTIN=1 for a package without voice=builtin)" >&2
		exit 1
	}
	[ -x "$diag_helper" ] || {
		echo "no diag helper at $diag_helper: run scripts/build-static.sh first (or MUDI_NO_BUILTIN=1 for a package without voice=builtin)" >&2
		exit 1
	}
	# It loads the firmware's diag library, like the data call helper.
	case "$(file -b "$diag_helper")" in
	*ARM\ aarch64*dynamically\ linked,\ interpreter\ /lib/ld-musl-aarch64.so.1*) ;;
	*)
		echo "$diag_helper is not an aarch64 binary for the firmware's musl: $(file -b "$diag_helper")" >&2
		exit 1
		;;
	esac
	case "$(file -b "$kmod")" in
	*ELF\ 64-bit\ LSB\ relocatable,\ ARM\ aarch64*) ;;
	*)
		echo "$kmod is not an aarch64 kernel module: $(file -b "$kmod")" >&2
		exit 1
		;;
	esac
	license="$license AND GPL-2.0-only"
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir -p "$work/data" "$work/control" "$out"

cp -R "$pkg/files/." "$work/data/"
# The GL admin panel's pages are served gzip'd (nginx gzip_static), like its own.
for f in "$work"/data/www/views/*.js; do
	gzip -9n "$f"
done
install -D -m 0755 "$bin" "$work/data/usr/sbin/mudi-imsd"
install -D -m 0755 "$helper" "$work/data/usr/sbin/mudi-dsi-helper"
if [ -n "$diag_helper" ]; then
	install -D -m 0755 "$diag_helper" "$work/data/usr/sbin/mudi-diag-helper"
fi
if [ -n "$kmod" ]; then
	install -D -m 0644 "$kmod" "$work/data/usr/lib/mudi-volte/mudi_voicemem.ko"
	# The module is under GPL-2.0, not the package's license: its terms
	# travel with it.
	install -D -m 0644 "$root/src/kmod/LICENSE" "$work/data/usr/share/doc/mudi-volte/mudi_voicemem.LICENSE"
fi
sed -i "s/@VERSION@/$ver/" "$work/data/usr/sbin/mudi-volte"
if [ -d "$pkg/licenses" ]; then
	mkdir -p "$work/data/usr/share/doc/mudi-volte"
	cp -R "$pkg/licenses" "$work/data/usr/share/doc/mudi-volte/"
	[ -f "$pkg/THIRD_PARTY.md" ] && cp "$pkg/THIRD_PARTY.md" "$work/data/usr/share/doc/mudi-volte/"
fi
# The package's own terms travel with it: the license asks that every copy
# carries them together with the Required Notice line.
for f in LICENSE NOTICE; do
	install -D -m 0644 "$root/$f" "$work/data/usr/share/doc/mudi-volte/$f"
done
find "$work/data" -type d -exec chmod 0755 {} +
find "$work/data" -type f -exec chmod 0644 {} +
chmod 0755 "$work/data/usr/sbin/mudi-imsd" "$work/data/usr/sbin/mudi-dsi-helper" \
	"$work/data/usr/sbin/mudi-volte" "$work/data/etc/init.d/mudi-volte" \
	"$work/data/etc/init.d/mudi-volte-restore" \
	"$work/data/usr/share/mudi-screen/apps/volte/app.sh"
[ ! -f "$work/data/usr/sbin/mudi-diag-helper" ] || chmod 0755 "$work/data/usr/sbin/mudi-diag-helper"
chmod 0600 "$work/data/etc/config/mudi-volte" # phones' SIP passwords end up here

size=$(du -sk "$work/data" | cut -f1)
sed -e "s/@VERSION@/$ver/" -e "s/@SIZE@/$((size * 1024))/" -e "s/@LICENSE@/$license/" \
	"$pkg/control/control.in" >"$work/control/control"
for f in conffiles postinst prerm postrm; do
	cp "$pkg/control/$f" "$work/control/$f"
done
chmod 0644 "$work/control/control" "$work/control/conffiles"
chmod 0755 "$work/control/postinst" "$work/control/prerm" "$work/control/postrm"

mktar() { # dir → gzip'd tar on stdout, the way OpenWrt's ipkg-build packs
	tar --format=gnu --numeric-owner --owner=0 --group=0 --sort=name \
		--mtime="@$epoch" -C "$1" -cf - . | gzip -9n
}
mktar "$work/data" >"$work/data.tar.gz"
mktar "$work/control" >"$work/control.tar.gz"
echo 2.0 >"$work/debian-binary"
touch -d "@$epoch" "$work/debian-binary" "$work/data.tar.gz" "$work/control.tar.gz"
tar --format=gnu --numeric-owner --owner=0 --group=0 --mtime="@$epoch" -C "$work" \
	-cf - ./debian-binary ./data.tar.gz ./control.tar.gz | gzip -9n >"$out/$ipk"

sum=$(sha256sum "$out/$ipk" | cut -d' ' -f1)
sed -e "s|@VERSION@|$ver|g" -e "s|@BASE_URL@|$base_url|g" -e "s|@SHA256@|$sum|g" \
	"$pkg/install.sh.in" >"$out/install.sh"
chmod 0755 "$out/install.sh"
(cd "$out" && sha256sum "$ipk" install.sh >SHA256SUMS)

echo "== $out"
ls -la "$out"
echo "== package contents"
tar -xzOf "$out/$ipk" ./data.tar.gz | tar -tzvf - | awk '{print $1, $3, $6}'
