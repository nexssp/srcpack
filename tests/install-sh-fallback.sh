#!/bin/sh
set -eu

root=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)
tmp=$(mktemp -d "${TMPDIR:-/tmp}/srcpack-installer-test.XXXXXX")
trap 'rm -rf "$tmp"' EXIT HUP INT TERM
mkdir -p "$tmp/fake-bin" "$tmp/package" "$tmp/fixture" "$tmp/install-api" "$tmp/install-redirect" "$tmp/install-failure"

cat >"$tmp/package/srcpack" <<'EOF'
#!/bin/sh
[ "${1:-}" = --help ]
EOF
chmod 0755 "$tmp/package/srcpack"
tar -czf "$tmp/fixture/srcpack_1.2.3_linux_amd64.tar.gz" -C "$tmp/package" srcpack
archive_hash=$(sha256sum "$tmp/fixture/srcpack_1.2.3_linux_amd64.tar.gz" | awk '{print $1}')
printf '%s  %s\n' "$archive_hash" srcpack_1.2.3_linux_amd64.tar.gz >"$tmp/fixture/srcpack_1.2.3_checksums.txt"

cat >"$tmp/fake-bin/uname" <<'EOF'
#!/bin/sh
case "${1:-}" in
  -s) printf 'Linux\n' ;;
  -m) printf 'x86_64\n' ;;
  *) exit 2 ;;
esac
EOF
cat >"$tmp/fake-bin/curl" <<'EOF'
#!/bin/sh
set -eu
out=
config=
url=
while [ "$#" -gt 0 ]; do
  case "$1" in
    -o) out=$2; shift 2 ;;
    --config) config=$2; shift 2 ;;
    -w) shift 2 ;;
    --retry) shift 2 ;;
    -*) shift ;;
    http://*|https://*) url=$1; shift ;;
    *) shift ;;
  esac
done
if [ -n "$config" ] && grep -F 'Authorization: Bearer test-token' "$config" >/dev/null 2>&1; then
  printf 'authorized\n' >> "$FAKE_AUTH_LOG"
fi
case "$url" in
  https://api.github.com/repos/nexssp/srcpack/releases/latest)
    printf 'api\n' >> "$FAKE_REQUEST_LOG"
    if [ "${FAKE_API_SUCCESS:-0}" = 1 ]; then
      printf '{"tag_name":"v1.2.3"}\n' > "$out"
    else
      exit 22
    fi
    ;;
  https://github.com/nexssp/srcpack/releases/latest)
    printf 'redirect\n' >> "$FAKE_REQUEST_LOG"
    if [ "${FAKE_REDIRECT_FAIL:-0}" = 1 ]; then exit 22; fi
    printf 'https://github.com/nexssp/srcpack/releases/tag/v1.2.3'
    ;;
  */srcpack_1.2.3_linux_amd64.tar.gz)
    cp "$FAKE_FIXTURE/srcpack_1.2.3_linux_amd64.tar.gz" "$out"
    ;;
  */srcpack_1.2.3_checksums.txt)
    cp "$FAKE_FIXTURE/srcpack_1.2.3_checksums.txt" "$out"
    ;;
  *)
    printf 'unexpected mock URL: %s\n' "$url" >&2
    exit 2
    ;;
esac
EOF
chmod 0755 "$tmp/fake-bin/uname" "$tmp/fake-bin/curl"

run_installer() {
  env \
    PATH="$tmp/fake-bin:$PATH" \
    HOME="$tmp/home" \
    TMPDIR="$tmp" \
    FAKE_FIXTURE="$tmp/fixture" \
    FAKE_AUTH_LOG="$tmp/auth.log" \
    FAKE_REQUEST_LOG="$tmp/request.log" \
    "$@"
}

: >"$tmp/auth.log"
: >"$tmp/request.log"
run_installer GITHUB_TOKEN=test-token FAKE_API_SUCCESS=1 sh "$root/install.sh" --install-dir "$tmp/install-api"
[ -x "$tmp/install-api/srcpack" ] || {
  printf 'API path did not install an executable\n' >&2
  exit 1
}
[ "$(cat "$tmp/auth.log")" = authorized ] || {
  printf 'installer did not send GITHUB_TOKEN to the API request\n' >&2
  exit 1
}
[ "$(cat "$tmp/request.log")" = api ] || {
  printf 'installer did not prefer a successful API response\n' >&2
  exit 1
}

: >"$tmp/request.log"
run_installer FAKE_API_SUCCESS=0 sh "$root/install.sh" --install-dir "$tmp/install-redirect"
[ -x "$tmp/install-redirect/srcpack" ] || {
  printf 'redirect fallback did not install an executable\n' >&2
  exit 1
}
[ "$(cat "$tmp/request.log")" = "$(printf 'api\nredirect')" ] || {
  printf 'installer did not use the redirect after API failure\n' >&2
  exit 1
}

: >"$tmp/request.log"
if failure_output=$(run_installer FAKE_API_SUCCESS=0 FAKE_REDIRECT_FAIL=1 sh "$root/install.sh" --install-dir "$tmp/install-failure" 2>&1); then
  printf 'installer unexpectedly succeeded when both latest-release lookups failed\n' >&2
  exit 1
fi
case "$failure_output" in
*'--version VERSION'*) ;;
*)
  printf 'failure did not include a useful --version hint: %s\n' "$failure_output" >&2
  exit 1
  ;;
esac

printf 'shell installer fallback tests passed\n'
