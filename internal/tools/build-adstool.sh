#!/usr/bin/env bash
# Build the vendored C++ adstool (standalone variant).
# Uses g++ directly; cmake/meson are not required.
set -euo pipefail
cd "$(dirname "$0")/../.."

ADS=internal/third_party/ADS
SRC=$ADS/AdsLib
OUT=internal/build/adstool
OBJ=$OUT/obj
mkdir -p "$OBJ"

# Secure ADS (TLS) mirrors the root CMakeLists.txt WITH_TLS=AUTO:
# enable it when OpenSSL headers are available.
TLS_DEFSTR=""
TLS_LIBSTR=""
if [ -f /usr/include/openssl/ssl.h ] || pkg-config --exists openssl 2>/dev/null; then
	TLS_DEFSTR="-DBHF_ADS_TLS"
	TLS_LIBSTR="-lssl -lcrypto"
	echo "Secure ADS (TLS): ON"
else
	echo "Secure ADS (TLS): OFF (no OpenSSL headers)"
fi

# Source list mirrors AdsLib/CMakeLists.txt (standalone target).
SRCS=(
	"$SRC"/standalone/AdsLib.cpp
	"$SRC"/standalone/AmsConnection.cpp
	"$SRC"/standalone/AmsNetId.cpp
	"$SRC"/standalone/AmsPort.cpp
	"$SRC"/standalone/AmsRouter.cpp
	"$SRC"/standalone/AmsSocket.cpp
	"$SRC"/standalone/NotificationDispatcher.cpp
	"$SRC"/AdsDef.cpp
	"$SRC"/AdsDevice.cpp
	"$SRC"/AdsFile.cpp
	"$SRC"/AdsLib.cpp
	"$SRC"/ECatAccess.cpp
	"$SRC"/Frame.cpp
	"$SRC"/LicenseAccess.cpp
	"$SRC"/Log.cpp
	"$SRC"/MasterDcStatAccess.cpp
	"$SRC"/RTimeAccess.cpp
	"$SRC"/RegistryAccess.cpp
	"$SRC"/RouterAccess.cpp
	"$SRC"/Sockets.cpp
	"$SRC"/SymbolAccess.cpp
	"$SRC"/SysServAccess.cpp
	"$SRC"/bhf/ParameterList.cpp
	"$ADS"/AdsTool/main.cpp
)
if [ -n "$TLS_DEFSTR" ]; then
	SRCS+=("$SRC"/standalone/TlsSocket.cpp)
fi

# Compile flags mirror the root CMakeLists.txt (GNU path).
compile_one() {
	local src=$1
	local rel=${src#internal/third_party/ADS/}
	g++ -std=c++14 -O2 -D_GNU_SOURCE -DCONFIG_DEFAULT_LOGLEVEL=1 \
		$TLS_DEFSTR \
		-I"$SRC" -pthread -c "$src" -o "$OBJ/${rel//\//_}.o"
}
export -f compile_one
export OBJ SRC TLS_DEFSTR

printf '%s\n' "${SRCS[@]}" | xargs -P 8 -I{} bash -c 'compile_one "$1"' _ {}

g++ -pthread -o "$OUT/adstool" "$OBJ"/*.o $TLS_LIBSTR
echo "built: $OUT/adstool"