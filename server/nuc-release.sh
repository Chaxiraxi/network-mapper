#!/usr/bin/env bash
# Run from the managed dev worktree on the NUC. Production operations are explicit.
set -euo pipefail
umask 077

mode=${1:?build, tests, scratch, stop-dev, proxy-check, deploy, check or rollback expected}
stack="$HOME/Stack"
prod="$stack/network-mapper"
dev="$stack/network-mapper-dev"
ops="$prod/.ops"
active="$stack/docker-compose.network-mapper.yml"
compose=(docker compose --project-directory "$dev" -f "$dev/compose.dev.yml")
running=(docker compose --project-directory "$stack" -p network-mapper)
test "$(git -C "$dev" rev-parse --show-toplevel)" = "$dev"
test "$(git -C "$dev" branch --show-current)" = dev

manifest() {
    git -C "$dev" ls-files --cached --others --exclude-standard -z -- app tests nuc-release.sh |
        sort -zu |
        (cd "$dev"; xargs -0 -r sha256sum)
}

check_build() {
    cmp -s <(manifest) "$dev/out/source.sha256"
    (cd "$dev/out"; sha256sum --quiet -c binary.sha256)
}

verify_prod_layout() {
    test "$(git -C "$prod" rev-parse --show-toplevel)" = "$prod"
    test "$(git -C "$prod" branch --show-current)" = main
    test "$(git -C "$dev" rev-parse --path-format=absolute --git-common-dir)" =          "$(git -C "$prod" rev-parse --path-format=absolute --git-common-dir)"
    test -d "$ops" && test ! -L "$ops"
    test "$(stat -c '%a' "$ops")" = 700
    git -C "$prod" check-ignore -q .ops/rollback
}

snapshot() {
    docker run -i --rm --network none --read-only --cap-drop ALL --tmpfs /tmp:rw,nosuid,nodev \
        --user 65534:65534 --mount type=volume,source=network-mapper-v01-data,target=/data,readonly \
        python:3.14-alpine python - <<'PY'
import pathlib, shutil, sqlite3, sys
with sqlite3.connect("file:/data/network-mapper.sqlite?mode=ro", uri=True) as source:
    with sqlite3.connect("/tmp/backup.sqlite") as target:
        source.backup(target)
        assert target.execute("pragma integrity_check").fetchone() == ("ok",)
with pathlib.Path("/tmp/backup.sqlite").open("rb") as backup:
    shutil.copyfileobj(backup, sys.stdout.buffer)
PY
}

install_compose() {
    local temp
    temp=$(mktemp "$stack/.network-mapper-compose.XXXXXX")
    install -m 0600 "$1" "$temp"
    mv -fT "$temp" "$active"
}

render_compose() {
    python3 - "$@" <<'PY'
import pathlib, re, sys
source,dest=map(pathlib.Path,sys.argv[1:3])
old,new,timeout=sys.argv[3:]
compose,changes=re.subn(r"(?m)^([ \t]*image:[ \t]*)"+re.escape(old)+r"([ \t]*)$", lambda m:m[1]+new+m[2], source.read_text())
assert changes==1
if timeout:
    assert re.fullmatch(r"[1-9][0-9]?m", timeout)
    pattern=r"(?m)^([ \t]*caddy[.]reverse_proxy[.]transport[.]response_header_timeout:[ \t]*)[0-9]+[sm]([ \t]*)$"
    compose,changes=re.subn(pattern,lambda m:m[1]+timeout+m[2],compose)
    assert changes==1
dest.write_text(compose)
PY
}

restore() {
    local old_ref old_id
    test -d "$ops/rollback"
    if [ -f "$ops/rollback/image-ref" ]; then
        read -r old_ref < "$ops/rollback/image-ref"
    else
        old_ref=$(awk '$1=="image:" && $2~/^network-mapper:v/ {print $2}' "$ops/rollback/compose.yml")
    fi
    read -r old_id < "$ops/rollback/image-id"
    [[ "$old_ref" =~ ^network-mapper:v[0-9]+[.][0-9]+[.][0-9]+$ ]]
    test "$(docker image inspect --format '{{.Id}}' "$old_ref")" = "$old_id"
    verify_backup
    "${running[@]}" -f "$ops/rollback/compose.yml" config -q
    install_compose "$ops/rollback/compose.yml"
    "${running[@]}" -f "$active" up -d --no-deps --no-build --pull never network-mapper
}

verify_backup() (
    cd "$ops/rollback"
    if [ -f backup.sha256 ]; then
        sha256sum --quiet -c backup.sha256
    else
        sha256sum --quiet -c SHA256SUMS
    fi
)

check_http() {
    python3 - "$@" <<'PY'
import hashlib, json, subprocess, sys, time, urllib.error, urllib.request
version, html = sys.argv[1:]
state = json.loads(subprocess.check_output(["docker", "inspect", "network-mapper"]))[0]
token = next((value.split("=", 1)[1] for value in state["Config"]["Env"] if value.startswith("BEARER_TOKEN=")), None)
assert token
def fetch(path, auth=None):
    request = urllib.request.Request("https://netmap.chaxiraxi.ch"+path, headers={"Authorization":"Bearer "+auth} if auth else {})
    try:
        with urllib.request.urlopen(request, timeout=4) as response:
            return response.status, response.read(262144), response.headers
    except urllib.error.HTTPError as error:
        return error.code, b"", error.headers

for _ in range(15):
    try:
        code, page, headers = fetch("/")
        assert code == 200 and hashlib.sha256(page).hexdigest() == html
        assert "script-src 'self'" in headers.get("Content-Security-Policy", "")
        assert "no-store" in headers.get("Cache-Control", "")
        code, payload, _ = fetch("/v1/capabilities", token)
        assert code == 200
        caps = json.loads(payload)
        assert caps["apiVersion"] == 1 and caps["serverVersion"] == version
        private_paths = ["/api/v1/sync","/api/v1/map","/api/v1/compare/map","/api/v1/community/settings"]
        if tuple(map(int,version.split("."))) >= (0,8,0):
            private_paths.append("/api/v1/itineraries")
        if tuple(map(int,version.split("."))) >= (0,8,1):
            private_paths.append("/api/v1/itineraries/unassigned")
        if tuple(map(int,version.split("."))) >= (0,8,2):
            private_paths.append("/api/v1/itineraries/00000000-0000-4000-8000-000000000000/comparison")
        if tuple(map(int,version.split("."))) >= (0,8,3):
            private_paths.append("/api/v1/portability/devices")
        if tuple(map(int,version.split("."))) >= (0,9,0):
            code, payload, headers = fetch("/api/v1/auth/registration")
            assert code == 200 and json.loads(payload)["mode"] in ("closed","invite","open")
            assert "no-store" in headers.get("Cache-Control","")
            private_paths.extend(("/api/v1/admin/registration","/api/v1/admin/invitations"))
        for path in private_paths:
            assert fetch(path)[0] == 401 and fetch(path,token)[0] == 401
        print("HTTPS, production assets, private routes and legacy capabilities verified")
        break
    except (AssertionError, OSError, ValueError):
        time.sleep(1)
else:
    raise SystemExit("Production verification failed")
PY
}

case "$mode" in
build)
    mkdir -p "$dev/out"
    manifest > "$dev/out/source.sha256"
    "${compose[@]}" run -T --rm --no-deps compile </dev/null
    (cd "$dev/out"; sha256sum network-mapper > binary.sha256)
    check_build
    "${compose[@]}" build app
    "${compose[@]}" up -d --no-deps app
    ;;
tests)
    check_build
    "${compose[@]}" run -T --rm --no-deps tests </dev/null
    check_build
    ;;
scratch)
    check_build
    scratch=$(mktemp -d "$dev/out/scratch.XXXXXX")
    trap 'rm -rf -- "$scratch"' EXIT
    chmod 0700 "$scratch"
    mkdir "$scratch/data"
    "${compose[@]}" run -T --rm --no-deps compile go test -c -p=2 -o "/out/${scratch##*/}/test-linux" . </dev/null
    cat > "$scratch/Dockerfile" <<'DOCKER'
FROM scratch
COPY test-linux /test
ENTRYPOINT ["/test"]
DOCKER
    printf '%s\n' '*' '!test-linux' > "$scratch/.dockerignore"
    scratch_image=$(docker build -q -t network-mapper-dev-scratch:local "$scratch")
    for setting in NM_TEST_CONFIGURE_SQLITE=1 SQLITE_TMPDIR=/data; do
        docker run --rm --network none --read-only --cap-drop ALL --security-opt no-new-privileges \
            --user "$(id -u):$(id -g)" --cpus 1 --memory 384m --pids-limit 64 \
            --mount "type=bind,source=$scratch/data,target=/data" \
            -e NM_SCRATCH_ROOT=/data -e "$setting" "$scratch_image" \
            -test.run '^TestMapLargeArchiveWithReadOnlyScratch$' -test.v
    done
    check_build
    ;;
stop-dev)
    "${compose[@]}" stop app
    ;;
proxy-check)
    version=${2:?candidate version expected}
    timeout=${3:?service response timeout expected}
    [[ "$version" =~ ^[0-9]+[.][0-9]+[.][0-9]+$ ]]
    verify_prod_layout
    temp=$(mktemp "$ops/.compose-proxy-check.XXXXXX")
    trap 'rm -f -- "$temp"' EXIT
    previous_ref=$(docker inspect --format '{{.Config.Image}}' network-mapper)
    render_compose "$active" "$temp" "$previous_ref" "network-mapper:v$version" "$timeout"
    "${running[@]}" -f "$temp" config -q
    python3 - "$active" "$temp" "$timeout" <<'PY'
import pathlib, sys
before,after=(pathlib.Path(p).read_text().splitlines() for p in sys.argv[1:3])
assert len(before)==len(after)
diff=[(x.strip(),y.strip()) for x,y in zip(before,after) if x!=y]
assert len(diff)==2
assert sum(x.startswith("image: network-mapper:v") and y.startswith("image: network-mapper:v") for x,y in diff)==1
prefix="caddy.reverse_proxy.transport.response_header_timeout: "
assert sum(x.startswith(prefix) and y==prefix+sys.argv[3] for x,y in diff)==1
print("Compose valid: only Network Mapper image and response header timeout change")
PY
    ;;
check)
    version=${2:?release version expected}
    verify_prod_layout
    html=$(sha256sum "$prod/app/web/index.html" | cut -d' ' -f1)
    check_http "$version" "$html"
    if [ -e "$ops/rollback" ]; then
        verify_backup
    fi
    ;;
rollback)
    verify_prod_layout
    restore
    ;;
deploy)
    version=${2:?validated release version expected}
    commit=${3:?validated dev git commit expected}
    expected=${4:?validated source manifest fingerprint expected}
    response_timeout=${5:-}
    [[ "$version" =~ ^(0|[1-9][0-9]*)[.](0|[1-9][0-9]*)[.](0|[1-9][0-9]*)$ ]]
    [[ "$commit" =~ ^[0-9a-f]{40}$ && "$expected" =~ ^[0-9a-f]{64}$ ]]
    verify_prod_layout
    exec 9>"$ops/release.lock"
    flock -n 9
    test -z "$(git -C "$prod" status --porcelain)"
    test -z "$(git -C "$dev" status --porcelain)"
    test "$(git -C "$dev" rev-parse HEAD)" = "$commit"
    git -C "$prod" merge-base --is-ancestor HEAD "$commit"
    if git -C "$prod" show-ref --verify --quiet "refs/tags/v$version"; then
        echo "Release tag already exists" >&2
        exit 1
    fi
    check_build
    test "$(sha256sum "$dev/out/source.sha256" | cut -d' ' -f1)" = "$expected"

    previous_ref=$(docker inspect --format '{{.Config.Image}}' network-mapper)
    previous_id=$(docker inspect --format '{{.Image}}' network-mapper)
    [[ "$previous_ref" =~ ^network-mapper:v[0-9]+[.][0-9]+[.][0-9]+$ ]]
    test "$previous_ref" != "network-mapper:v$version"
    test "$(docker image inspect --format '{{.Id}}' "$previous_ref")" = "$previous_id"
    pending=$(mktemp -d "$ops/.rollback.XXXXXX")
    build=$(mktemp -d "$dev/out/.release.XXXXXX")
    cleanup() {
        rm -rf -- "$build"
        if [ -n "$pending" ]; then rm -rf -- "$pending"; fi
    }
    trap cleanup EXIT
    install -m 0755 "$dev/out/network-mapper" "$build/network-mapper"
    cat > "$build/Dockerfile" <<'DOCKER'
FROM scratch
COPY --chmod=755 network-mapper /network-mapper
USER 65534:65534
EXPOSE 8080
ENTRYPOINT ["/network-mapper"]
DOCKER
    docker build -q --pull=false --label network-mapper.release.managed=1 -t "network-mapper:v$version" "$build"
    install -m 0600 "$active" "$pending/compose.yml"
    printf '%s\n' "$previous_ref" > "$pending/image-ref"
    printf '%s\n' "$previous_id" > "$pending/image-id"
    snapshot > "$pending/database.sqlite"
    test -s "$pending/database.sqlite"
    (cd "$pending"; sha256sum database.sqlite compose.yml image-ref image-id > backup.sha256)
    render_compose "$pending/compose.yml" "$build/compose.yml" "$previous_ref" "network-mapper:v$version" "$response_timeout"
    "${running[@]}" -f "$build/compose.yml" config -q
    obsolete_ref=
    obsolete_id=
    if [ -f "$ops/rollback/image-ref" ] && [ -f "$ops/rollback/image-id" ]; then
        read -r obsolete_ref < "$ops/rollback/image-ref"
        read -r obsolete_id < "$ops/rollback/image-id"
    fi
    python3 - "$pending" "$ops/rollback" <<'PY'
import ctypes, os, pathlib, sys
current, destination = map(pathlib.Path, sys.argv[1:])
if not destination.exists():
    current.rename(destination)
else:
    assert destination.is_dir() and not destination.is_symlink()
    libc = ctypes.CDLL(None, use_errno=True)
    if libc.renameat2(-100, os.fsencode(current), -100, os.fsencode(destination), 2):
        errno = ctypes.get_errno()
        raise OSError(errno, os.strerror(errno))
PY
    # After an exchange, the temporary name holds the previous rollback snapshot.
    if [ -d "$pending" ]; then rm -rf -- "$pending"; fi
    pending=

    git -C "$prod" merge --ff-only --no-edit "$commit"
    rollback_on_failure() {
        local code=$?
        trap - EXIT
        if [ "$code" -ne 0 ]; then
            set +e
            (set -e; restore)
            local restore_status=$?
            set -e
            if [ "$restore_status" -ne 0 ]; then echo "Rollback failed; inspect the service" >&2; fi
        fi
        cleanup
        exit "$code"
    }
    trap rollback_on_failure EXIT
    install_compose "$build/compose.yml"
    "${running[@]}" -f "$active" up -d --no-deps --no-build --pull never network-mapper
    html=$(sha256sum "$prod/app/web/index.html" | cut -d' ' -f1)
    check_http "$version" "$html"
    git -C "$prod" tag "v$version" "$commit"
    trap cleanup EXIT
    if [[ "$obsolete_ref" =~ ^network-mapper:v[0-9]+[.][0-9]+[.][0-9]+$ &&
          "$obsolete_ref" != "$previous_ref" && "$obsolete_ref" != "network-mapper:v$version" &&
          "$obsolete_id" =~ ^sha256:[0-9a-f]{64}$ && "$obsolete_id" != "$previous_id" ]]; then
        owned=$(docker image inspect --format '{{.Id}} {{ index .Config.Labels "network-mapper.release.managed" }}' "$obsolete_ref" 2>/dev/null || true)
        if [ "$owned" = "$obsolete_id 1" ] && [ -z "$(docker ps -aq --filter "ancestor=$obsolete_id")" ]; then
            if ! docker image rm "$obsolete_ref"; then
                echo "Previous managed image remains available" >&2
            fi
        fi
    fi
    ;;
*)
    exit 2
    ;;
esac
