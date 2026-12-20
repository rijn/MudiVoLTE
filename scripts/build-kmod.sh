#!/bin/sh
# Build the kernel module mudi_voicemem (src/kmod) for the kernel of the
# GL-E5800, for the line on the modem's own voice stack (voice=builtin).
#
#   scripts/build-kmod.sh CONFIG [OUT]
#
# CONFIG is the router's kernel configuration: copy it with
#   ssh root@192.168.8.1 'zcat /proc/config.gz' > e5800.config
# OUT defaults to build/static/mudi_voicemem.ko, where package/build.sh
# picks it up.
#
# The router's kernel is 5.15.170 from Android common; the headers come from
# Android common at 5.15.167 with the three stable patches of kernel.org up
# to 5.15.170, configured with the router's own configuration. The firmware
# loads modules without signatures or symbol versions, so a module built
# against these headers loads when its vermagic and the layout of its module
# structure match. Set REFERENCE_MODULE to a module of the router
# (/lib/modules/5.15.170-perf/option.ko) to have both compared.
#
# Needs clang, lld, llvm, flex, bison, bc and libelf (Debian: clang lld llvm
# flex bison bc libelf-dev libssl-dev), about 1.5 GB of disk and internet
# access the first time.
set -eu
[ $# -ge 1 ] || { echo "usage: $0 CONFIG [OUT]" >&2; exit 2; }
root=$(cd "$(dirname "$0")/.." && pwd)
config=$(cd "$(dirname "$1")" && pwd)/$(basename "$1")
out=${2:-$root/build/static/mudi_voicemem.ko}
cache=${KMOD_CACHE:-$root/build/kmod}
base=8713724d30812e48201522f58806de9f4fb64178 # Android common, 5.15.167
release=5.15.170-perf

mkdir -p "$cache/dl" "$cache/build"
cd "$cache/dl"

# fetch FILE URL CHECK: download into FILE.part and move it into place only
# when whole and right. CHECK is a sha256, or "gzip" for the archive of
# Android common: gitiles builds it anew for each download, so it is pinned
# by the hash of the tree in it (below) instead. A file already here is
# checked again: an older version of this script kept broken ones.
fetch() {
	if [ -s "$1" ] && good "$1" "$3"; then
		return 0
	fi
	rm -f "$1" "$1.part"
	curl -fL --retry 3 -o "$1.part" "$2"
	good "$1.part" "$3" || {
		rm -f "$1.part"
		echo "$1: the download is broken or not the one expected" >&2
		exit 1
	}
	mv -f "$1.part" "$1"
}
good() {
	if [ "$2" = gzip ]; then
		gzip -t "$1" 2>/dev/null
	else
		[ "$(sha256sum "$1" | cut -d' ' -f1)" = "$2" ]
	fi
}

# The tree of Android common at $base: the sha256 of the list of its files
# with their sha256, and of its symbolic links with their targets.
tree_sha256=b57756e980e12b39bc7cb6fffc1252de258b18272a1635d34d9d6676e3072576
tree_hash() {
	(
		cd "$1"
		find . -type f -print | LC_ALL=C sort | xargs -d '\n' sha256sum
		find . -type l -printf '%p -> %l\n' | LC_ALL=C sort
	) | sha256sum | cut -d' ' -f1
}

# The stable patches of kernel.org repeat some changes Android common already
# has: patch skips those hunks or refuses them, in these files only, and none
# of them is a header the module uses. Any other refusal stops the build.
expected_rejects='Documentation/ABI/testing/sysfs-fs-f2fs
drivers/dma-buf/heaps/cma_heap.c
drivers/net/macsec.c
drivers/usb/dwc3/core.h
drivers/usb/host/xhci.h
fs/f2fs/data.c
fs/f2fs/f2fs.h
fs/f2fs/file.c
fs/f2fs/segment.h
fs/f2fs/super.c
fs/f2fs/xattr.c
fs/nfsd/filecache.c
fs/nfsd/nfs4xdr.c
fs/nfsd/vfs.c
include/linux/usb/gadget.h
include/linux/usb/usbnet.h
sound/usb/pcm.c'

fetch common.tar.gz "https://android.googlesource.com/kernel/common/+archive/$base.tar.gz" gzip
fetch patch-5.15.167-168.xz https://cdn.kernel.org/pub/linux/kernel/v5.x/incr/patch-5.15.167-168.xz \
	a25ea58d80e9794a65ab7d49fba9e8f7b793671fbecd28e39e2f6a3559ee6bec
fetch patch-5.15.168-169.xz https://cdn.kernel.org/pub/linux/kernel/v5.x/incr/patch-5.15.168-169.xz \
	6a5d3cfc850db5823e3138c0c20c1ef51e74290d6cbc3706314f331e4045e7e5
fetch patch-5.15.169-170.xz https://cdn.kernel.org/pub/linux/kernel/v5.x/incr/patch-5.15.169-170.xz \
	31de7a7b6933d1622bd27e02665f812510cf68497858f358a6fd66010df680db

# The source tree is made in src.tmp and becomes src only when complete: a
# half-unpacked or half-patched tree is never taken for a finished one.
if [ ! -e "$cache/src/.complete" ]; then
	rm -rf "$cache/src" "$cache/src.tmp"
	mkdir "$cache/src.tmp"
	tar -xzf common.tar.gz -C "$cache/src.tmp"
	got=$(tree_hash "$cache/src.tmp")
	[ "$got" = "$tree_sha256" ] || {
		echo "the Android common tree hashes to $got, not $tree_sha256" >&2
		exit 1
	}
	for p in 167-168 168-169 169-170; do
		rc=0
		xz -dc "patch-5.15.$p.xz" | (cd "$cache/src.tmp" && patch --batch --forward -p1 >"$cache/dl/patch-$p.log" 2>&1) || rc=$?
		[ "$rc" -le 1 ] || {
			echo "patch-5.15.$p failed (status $rc): $cache/dl/patch-$p.log" >&2
			exit 1
		}
	done
	rejects=$(cd "$cache/src.tmp" && find . -name '*.rej' | sed 's|^\./||; s|\.rej$||' | LC_ALL=C sort)
	[ "$rejects" = "$expected_rejects" ] || {
		echo "the stable patches were refused in other files than expected; refused in:" >&2
		printf '%s\n' "$rejects" >&2
		exit 1
	}
	find "$cache/src.tmp" \( -name '*.rej' -o -name '*.orig' \) -delete
	touch "$cache/src.tmp/.complete"
	mv "$cache/src.tmp" "$cache/src"
fi
make="make -C $cache/src O=$cache/build ARCH=arm64 LLVM=1"
if ! cmp -s "$config" "$cache/build/.config.router" 2>/dev/null || [ ! -e "$cache/build/include/config/kernel.release" ]; then
	cp "$config" "$cache/build/.config.router"
	cp "$config" "$cache/build/.config"
	$make olddefconfig >/dev/null
	$make -j"$(nproc)" modules_prepare >/dev/null
fi
[ "$(cat "$cache/build/include/config/kernel.release")" = "$release" ] || {
	echo "the headers are for $(cat "$cache/build/include/config/kernel.release"), not $release" >&2
	exit 1
}

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cp "$root/src/kmod/Makefile" "$root/src/kmod/mudi_voicemem.c" "$work/"
# Without Module.symvers of the vendor build modpost cannot resolve the
# kernel's symbols: they are checked against the router below instead.
$make M="$work" KBUILD_MODPOST_WARN=1 modules >"$work/build.log" 2>&1 || { tail -20 "$work/build.log"; exit 1; }
mkdir -p "$(dirname "$out")"
llvm-strip --strip-debug -o "$out" "$work/mudi_voicemem.ko"
[ "$(modinfo -F vermagic "$out")" = "$release SMP preempt mod_unload aarch64" ] || {
	echo "unexpected vermagic: $(modinfo -F vermagic "$out")" >&2
	exit 1
}
if [ -n "${REFERENCE_MODULE:-}" ]; then
	layout() {
		readelf -SW "$1" | awk '/gnu.linkonce.this_module/ && /PROGBITS/ {print $(NF-5)}'
		readelf -rW "$1" | sed -n '/rela.gnu.linkonce.this_module/,/^$/p' | awk 'NR > 2 && NF {print $1, $5}'
	}
	[ "$(layout "$out")" = "$(layout "$REFERENCE_MODULE")" ] || {
		echo "the module structure differs from $REFERENCE_MODULE" >&2
		exit 1
	}
	echo "module structure matches $REFERENCE_MODULE"
fi
echo "built $out"
echo "check on the router that every import is exported by its kernel:"
echo "  readelf -Ws $(basename "$out") | awk '\$7==\"UND\" && \$8!=\"\" {print \$8}'  # each one: grep __ksymtab_NAME /proc/kallsyms"
