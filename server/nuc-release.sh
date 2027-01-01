#!/usr/bin/env bash
# Run from the managed dev worktree on the NUC. Production operations are explicit.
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
        --user 65534:65534 --mount "type=volume,source=$release_volume,target=/data,readonly" \
        python:3.14-alpine python -I - <<'PY'
import pathlib, shutil, sqlite3, sys
with sqlite3.connect("file:/data/network-mapper.sqlite?mode=ro", uri=True) as source:
    with sqlite3.connect("/tmp/backup.sqlite") as target:
        source.backup(target)
        assert target.execute("pragma integrity_check").fetchone() == ("ok",)
        assert target.execute("pragma foreign_key_check").fetchone() is None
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
    python3 -I - "$@" <<'PY'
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
    local old_ref old_id expectation
    test -d "$ops/rollback"
    old_ref=$(read_rollback_ref)
    read -r old_id < "$ops/rollback/image-id"
    valid_release_ref "$old_ref"
    test "$(docker image inspect --format '{{.Id}}' "$old_ref")" = "$old_id"
    verify_backup
    verify_restore_compose "$ops/rollback/compose.yml" "$old_ref"
    expectation=$(release_html_expectation "$old_ref")
    install_compose "$ops/rollback/compose.yml"
    "${running[@]}" -f "$active" up -d --no-deps --no-build --pull never "$release_service"
    check_release "${old_ref##*:v}" "$expectation"
}

read_rollback_ref() {
    if [ -f "$ops/rollback/backup.sha256" ]; then
        cat "$ops/rollback/image-ref"
    else
        awk -v repo="$release_repository" '$1=="image:" && index($2,repo ":v")==1 {print $2}' "$ops/rollback/compose.yml"
    fi
}

replace_ops_snapshot() {
    python3 -I - "$@" <<'PY'
import ctypes, os, pathlib, sys
current, destination = map(pathlib.Path, sys.argv[1:])
assert current.is_dir() and not current.is_symlink()
assert not destination.is_symlink()
if not destination.exists():
    current.rename(destination)
else:
    assert destination.is_dir()
    libc = ctypes.CDLL(None, use_errno=True)
    if libc.renameat2(-100, os.fsencode(current), -100, os.fsencode(destination), 2):
        errno = ctypes.get_errno()
        raise OSError(errno, os.strerror(errno))
PY
}

verify_backup() (
    cd "$ops/rollback"
    if [ -f backup.sha256 ]; then
        verify_snapshot_manifest backup.sha256 database.sqlite compose.yml image-ref image-id
    else
        verify_snapshot_manifest SHA256SUMS database.sqlite compose.yml image-id --optional Dockerfile.network-mapper image-ref
    fi
)

verify_snapshot_manifest() {
    local manifest_file=$1
    if ! python3 -I - "$@" <<'PY'
from pathlib import Path
import re,sys
name, *files = sys.argv[1:]
path = Path(name)
if not path.is_file() or path.is_symlink():
    raise SystemExit(f"{name}: missing or unsafe checksum manifest")
manifest = path.read_text().splitlines()
mark = files.index("--optional") if "--optional" in files else len(files)
required, optional = set(files[:mark]), set(files[mark+1:])
entries = [re.fullmatch(r"[0-9a-f]{64} [ *](.+)", line) for line in manifest]
if not all(entries):
    raise SystemExit(f"{name}: malformed checksum entry")
names = {match[1] for match in entries}
if len(names) != len(entries) or not required <= names or not names <= required | optional:
    raise SystemExit(f"{name}: missing, unexpected or repeated backup file")
if not all(Path(file).is_file() and not Path(file).is_symlink() for file in names):
    raise SystemExit(f"{name}: missing or unsafe backup file")
PY
    then
        return 1
    fi
    sha256sum --quiet -c "$manifest_file"
}

rollback_identity() (
    cd "$ops/rollback"
    stat -c '%d:%i' .
    if [ -f backup.sha256 ]; then
        sha256sum backup.sha256
    else
        sha256sum SHA256SUMS
    fi
)

valid_release_ref() {
    [[ "$1" == "$release_repository:v"* && "${1#"$release_repository:v"}" =~ ^[0-9]+[.][0-9]+[.][0-9]+$ ]]
}

verify_restore_compose() {
    "${running[@]}" -f "$1" config --format json | python3 -I -c '
import json,sys
service, image, volume = sys.argv[1:]
c = json.load(sys.stdin)
s = c["services"][service]
assert s["image"] == image
mounts = [v for v in s["volumes"] if v["target"] == "/data"]
assert len(mounts) == 1
m = mounts[0]
assert m["type"] == "volume" and not m.get("read_only")
assert c["volumes"][m["source"]]["name"] == volume
' "$release_service" "$2" "$release_volume"
}

release_html_expectation() {
    local ref=$1 label
    valid_release_ref "$ref"
    label=$(docker image inspect --format '{{ with index .Config.Labels "network-mapper.release.index-sha256" }}{{ . }}{{ end }}' "$ref")
    if [ -n "$label" ]; then
        [[ "$label" =~ ^[0-9a-f]{64}$ ]]
        printf 'bytes:%s\n' "$label"
    else
        # Historical builds may retain Windows line endings that Git normalized.
        # Use the immutable release tag, independently of either worktree's HEAD.
        git -C "$prod" show "refs/tags/v${ref##*:v}:app/web/index.html" | python3 -I -c '
import hashlib,sys
print("lf:"+hashlib.sha256(sys.stdin.buffer.read().replace(b"\r\n", b"\n")).hexdigest())
'
    fi
}

check_release() {
    local version=$1 expected_image="$release_repository:v$1" running_ref running_id expected_id expectation
    valid_release_ref "$expected_image"
    running_ref=$(docker inspect --format '{{.Config.Image}}' "$release_container")
    running_id=$(docker inspect --format '{{.Image}}' "$release_container")
    expected_id=$(docker image inspect --format '{{.Id}}' "$expected_image")
    if [[ "$running_ref" != "$expected_image" || "$running_id" != "$expected_id" ]]; then
        echo "Running image does not match the requested release" >&2
        return 1
    fi
    expectation=${2:-$(release_html_expectation "$running_ref")}
    check_http "$version" "$expectation"
}

lock_release() {
    exec 9>"$ops/release.lock"
    flock -n "$@" 9
}

manual_restore() (
    local current current_id target target_id pending status
    current=$(docker inspect --format '{{.Config.Image}}' "$release_container")
    current_id=$(docker inspect --format '{{.Image}}' "$release_container")
    valid_release_ref "$current"
    test "$(docker image inspect --format '{{.Id}}' "$current")" = "$current_id"
    verify_restore_compose "$active" "$current"
    verify_backup
    target=$(read_rollback_ref)
    target_id=$(cat "$ops/rollback/image-id")
    valid_release_ref "$target"
    test "$(docker image inspect --format '{{.Id}}' "$target")" = "$target_id"
    verify_restore_compose "$ops/rollback/compose.yml" "$target"
    if [ "$current" = "$target" ]; then
        cmp -s "$active" "$ops/rollback/compose.yml"
        check_release "${current##*:v}"
        return
    fi
    pending=$(mktemp -d "$ops/.forward.XXXXXX")
    trap 'rm -rf -- "$pending"' EXIT
    install -m 0600 "$active" "$pending/compose.yml"
    printf '%s\n' "$current" > "$pending/image-ref"
    printf '%s\n' "$current_id" > "$pending/image-id"
    printf '%s\n' "$target" > "$pending/origin-ref"
    printf '%s\n' "$target_id" > "$pending/origin-id"
    sha256sum "$ops/rollback/compose.yml" | cut -d' ' -f1 > "$pending/origin-compose-hash"
    rollback_identity > "$pending/origin-rollback"
    (cd "$pending"; sha256sum compose.yml image-ref image-id origin-ref origin-id origin-compose-hash origin-rollback > forward.sha256)
    replace_ops_snapshot "$pending" "$ops/forward"
    set +e
    (set -e; restore)
    status=$?
    set -e
    if [ "$status" -ne 0 ]; then
        if ! cmp -s "$ops/forward/compose.yml" "$active"; then
            echo "Rollback check failed; restoring the preceding live configuration" >&2
            install_compose "$ops/forward/compose.yml"
            "${running[@]}" -f "$active" up -d --no-deps --no-build --pull never "$release_service"
            check_release "${current##*:v}"
        fi
        return "$status"
    fi
)

resume_release() {
    local version=$1 ref="$release_repository:v$1" source_ref source_id
    valid_release_ref "$ref"
    test -d "$ops/forward"
    test ! -L "$ops/forward"
    (cd "$ops/forward"; verify_snapshot_manifest forward.sha256 compose.yml image-ref image-id origin-ref origin-id origin-compose-hash origin-rollback)
    test "$(cat "$ops/forward/image-ref")" = "$ref"
    test "$(docker image inspect --format '{{.Id}}' "$ref")" = "$(cat "$ops/forward/image-id")"
    source_ref=$(cat "$ops/forward/origin-ref")
    source_id=$(cat "$ops/forward/origin-id")
    valid_release_ref "$source_ref"
    test "$(docker inspect --format '{{.Config.Image}}' "$release_container")" = "$source_ref"
    test "$(docker inspect --format '{{.Image}}' "$release_container")" = "$source_id"
    test "$(sha256sum "$active" | cut -d' ' -f1)" = "$(cat "$ops/forward/origin-compose-hash")"
    test "$(read_rollback_ref)" = "$source_ref"
    test "$(cat "$ops/rollback/image-id")" = "$source_id"
    verify_backup
    cmp -s <(rollback_identity) "$ops/forward/origin-rollback"
    verify_restore_compose "$ops/forward/compose.yml" "$ref"
    install_compose "$ops/forward/compose.yml"
    local status
    set +e
    (set -e; "${running[@]}" -f "$active" up -d --no-deps --no-build --pull never "$release_service"; check_release "$version")
    status=$?
    set -e
    if [ "$status" -ne 0 ]; then
        (set -e; restore)
        return "$status"
    fi
    rm -rf -- "$ops/forward"
}

release_http_program() {
    cat <<'PY'
import hashlib, json, subprocess, sys, time, urllib.error, urllib.request
version, expectation, container, url, *synthetic = sys.argv[1:]
representation, html = expectation.split(":", 1)
assert representation in ("bytes", "lf")
if synthetic:
    token, = synthetic
else:
    state = json.loads(subprocess.check_output(["docker", "inspect", container]))[0]
    token = next((value.split("=", 1)[1] for value in state["Config"]["Env"] if value.startswith("BEARER_TOKEN=")), None)
assert token
def fetch(path, auth=None):
    request = urllib.request.Request(url+path, headers={"Authorization":"Bearer "+auth} if auth else {})
    try:
        with urllib.request.urlopen(request, timeout=4) as response:
            return response.status, response.read(262144), response.headers
    except urllib.error.HTTPError as error:
        return error.code, b"", error.headers

for _ in range(15):
    try:
        code, page, headers = fetch("/")
        if representation == "lf":
            page = page.replace(b"\r\n", b"\n")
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
        print("Release HTML, private routes and legacy capabilities verified")
        break
    except (AssertionError, OSError, ValueError):
        time.sleep(1)
else:
    raise SystemExit("Production verification failed")
PY
}

release_http_runner() {
    python3 -I - "$@" "$release_container" "$release_url"
}

check_http() {
    release_http_program | release_http_runner "$@"
}

release_main() {
    mode=${1:?build, tests, scratch, stop-dev, proxy-check, deploy, check, rollback or resume expected}
    stack="$HOME/Stack"
    prod="$stack/network-mapper"; dev="$stack/network-mapper-dev"
    ops="$prod/.ops"; active="$stack/docker-compose.network-mapper.yml"
    release_repository=network-mapper; release_container=network-mapper; release_service=network-mapper
    release_volume=network-mapper-v01-data; release_url=https://netmap.chaxiraxi.ch
    compose=(docker compose --project-directory "$dev" -f "$dev/compose.dev.yml")
    running=(docker compose --project-directory "$stack" -p network-mapper)
    test "$(git -C "$dev" rev-parse --show-toplevel)" = "$dev"
    test "$(git -C "$dev" branch --show-current)" = dev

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
    python3 -I - "$active" "$temp" "$timeout" <<'PY'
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
    lock_release -s
    check_release "$version"
    if [ -e "$ops/rollback" ]; then
        verify_backup
    fi
    ;;
rollback)
    verify_prod_layout
    lock_release
    manual_restore
    ;;
resume)
    version=${2:?release to resume expected}
    verify_prod_layout
    lock_release
    resume_release "$version"
    ;;
deploy)
    version=${2:?validated release version expected}
    commit=${3:?validated dev git commit expected}
    expected=${4:?validated source manifest fingerprint expected}
    response_timeout=${5:-}
    [[ "$version" =~ ^(0|[1-9][0-9]*)[.](0|[1-9][0-9]*)[.](0|[1-9][0-9]*)$ ]]
    [[ "$commit" =~ ^[0-9a-f]{40}$ && "$expected" =~ ^[0-9a-f]{64}$ ]]
    verify_prod_layout
    lock_release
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
    verify_restore_compose "$active" "$previous_ref"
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
    html=$(sha256sum "$dev/app/web/index.html" | cut -d' ' -f1)
    docker build -q --pull=false --label network-mapper.release.managed=1 \
        --label "network-mapper.release.index-sha256=$html" -t "network-mapper:v$version" "$build"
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
    replace_ops_snapshot "$pending" "$ops/rollback"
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
    check_release "$version"
    git -C "$prod" tag "v$version" "$commit"
    trap cleanup EXIT
    rm -rf -- "$ops/forward"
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
}

if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
    set -euo pipefail
    umask 077
    release_main "$@"
fi
