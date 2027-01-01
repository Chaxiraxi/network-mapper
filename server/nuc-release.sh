#!/usr/bin/env bash
# Run on the NUC. The prepare phase only creates private release artifacts.
set -euo pipefail
umask 077
mode=${1:?init-dev, prepare, tests, scratch, stop-dev or deploy expected}
version=${2:?release version expected}
[[ "$version" =~ ^[0-9]+[.][0-9]+[.][0-9]+$ ]] || exit 2
key="v${version//./}"
dev="$HOME/network-mapper-dev-$key"
stage="$HOME/network-mapper-production-$key"
compose=(docker compose -f compose.dev.yml)
case "$mode" in
init-dev)
    prior=${3:?previous isolated version expected}
    port=${4:?isolated loopback port expected}
    [[ "$prior" =~ ^[0-9]+[.][0-9]+[.][0-9]+$ && "$port" =~ ^[0-9]{4,5}$ ]] || exit 2
    ((10#$port >= 1024 && 10#$port <= 65535))
    priorKey="v${prior//./}"
    template="$HOME/network-mapper-dev-$priorKey"
    cache="$HOME/network-mapper-release-go-cache"
    test ! -e "$dev"
    mkdir -p "$dev"/{app,data,out,tls}
    if [ ! -d "$cache" ]; then
        mkdir "$cache"
        cp -a "$template/go-cache/." "$cache/"
    fi
    ln -s "$cache" "$dev/go-cache"
    cp "$template"/Dockerfile.dev* "$dev/"
    cp "$template"/tls/localhost*.pem "$dev/tls/"
    cp "$template"/{accounts.private.json,.env} "$dev/"
    python3 - "$template" "$dev" "$priorKey" "$key" "$port" <<'PY'
import pathlib, re, sqlite3, sys
template, dev = map(pathlib.Path, sys.argv[1:3])
prior, version, port = sys.argv[3:]
compose = (template / "compose.dev.yml").read_text().replace(f"network-mapper-{prior}", f"network-mapper-{version}")
bind = re.search(r"127[.]0[.]0[.]1:(\d+):(\d+)", compose)
assert bind is not None and bind[1] == bind[2]
compose = compose.replace(f":{bind[1]}", f":{port}")
(dev / "compose.dev.yml").write_text(compose)
with sqlite3.connect(f"file:{template}/data/network-mapper.sqlite?mode=ro", uri=True) as old:
    with sqlite3.connect(dev / "data/network-mapper.sqlite") as new:
        old.backup(new)
        assert new.execute("pragma integrity_check").fetchone() == ("ok",)
PY
    touch "$dev/.managed-release-dev"
    ;;
stop-dev)
    cd "$dev"
    test -f .managed-release-dev
    "${compose[@]}" stop app
    ;;
deploy)
    expected=${3:?validated archive SHA-256 expected}
    image=${4:?validated image ID expected}
    archive=${5:?candidate archive filename expected}
    [[ "$expected" =~ ^[0-9a-f]{64}$ && "$image" =~ ^sha256:[0-9a-f]{64}$ && "$archive" =~ ^[a-zA-Z0-9_.-]+[.]tar$ ]] || exit 2
    test "$(sha256sum "$stage/candidate/$archive" | cut -d ' ' -f1)" = "$expected"
    test "$(docker image inspect --format '{{.Id}}' "network-mapper:v$version")" = "$image"
    git -C "$HOME/Stack/network-mapper" diff --quiet
    git -C "$HOME/Stack/network-mapper" diff --cached --quiet
    bash "$stage/deploy-production"
    ;;
tests)
    cd "$dev"
    "${compose[@]}" run -T --rm --no-deps tests </dev/null
    ;;
scratch)
    cd "$dev"
    scratch="$HOME/network-mapper-scratch-$key"
    mkdir -p "$scratch/data"
    "${compose[@]}" run -T --rm --no-deps compile go test -c -p=2 -o /out/scratch-test . </dev/null
    install -m 0755 out/scratch-test "$scratch/test-linux"
    cat > "$scratch/Dockerfile" <<'DOCKER'
FROM scratch
COPY test-linux /test
ENTRYPOINT ["/test"]
DOCKER
    printf '%s\n' '*' '!test-linux' > "$scratch/.dockerignore"
    docker build -q -t "network-mapper-scratch-$key:local" "$scratch"
    for setting in NM_TEST_CONFIGURE_SQLITE=1 SQLITE_TMPDIR=/data; do
        docker run --rm --network none --read-only --cap-drop ALL --security-opt no-new-privileges \
            --user "$(id -u):$(id -g)" --cpus 1 --memory 384m --pids-limit 64 \
            --mount "type=bind,source=$scratch/data,target=/data" \
            -e NM_SCRATCH_ROOT=/data -e "$setting" "network-mapper-scratch-$key:local" \
            -test.run '^TestMapLargeArchiveWithReadOnlyScratch$' -test.v
    done
    ;;
prepare)
    prior=${3:?previous version expected}
    [[ "$prior" =~ ^[0-9]+[.][0-9]+[.][0-9]+$ ]] || exit 2
    priorKey="v${prior//./}"
    stack="$HOME/Stack"
    prod="$stack/network-mapper"
    previous="$HOME/network-mapper-production-$priorKey"
    test ! -e "$stage"
    test -z "$(git -C "$prod" status --porcelain)"
    test "$(git -C "$prod" describe --tags --exact-match)" = "v$prior"
    test "$(docker inspect --format '{{.Config.Image}}' network-mapper)" = "network-mapper:v$prior"
    mkdir -p "$stage"/{backup,candidate/out}
    install -m 0600 "$stack/docker-compose.network-mapper.yml" "$stage/backup/compose.yml"
    install -m 0600 "$stack/Dockerfile.network-mapper" "$stage/backup/Dockerfile.network-mapper"
    docker inspect network-mapper > "$stage/backup/container.json"
    docker inspect --format '{{.Image}}' network-mapper > "$stage/backup/image-id"
    docker image save "network-mapper:v$prior" > "$stage/backup/image.tar"
    sha256sum "$stage/backup/image.tar" > "$stage/backup/image.tar.sha256"
    git -C "$prod" archive --format=tar HEAD > "$stage/backup/sources.tar"
    git -C "$prod" bundle create "$stage/backup/history.bundle" --all
    docker run -i --rm --network none --read-only --cap-drop ALL --tmpfs /tmp:rw,nosuid,nodev \
        --user 65534:65534 --mount type=volume,source=network-mapper-v01-data,target=/data,readonly \
        python:3.14-alpine python - > "$stage/backup/database.sqlite" <<'PY'
import pathlib, sqlite3, sys
with sqlite3.connect("file:/data/network-mapper.sqlite?mode=ro", uri=True) as source:
    with sqlite3.connect("/tmp/backup.sqlite") as target:
        source.backup(target)
        assert target.execute("pragma integrity_check").fetchone() == ("ok",)
        for table in ("trips", "archive_chunks", "map_projections", "community_consent", "map_quality_index"):
            print(table, target.execute(f"select count(*) from {table}").fetchone()[0], file=sys.stderr)
sys.stdout.buffer.write(pathlib.Path("/tmp/backup.sqlite").read_bytes())
PY
    test -s "$stage/backup/database.sqlite"
    sha256sum "$stage/backup/database.sqlite" > "$stage/backup/database.sqlite.sha256"
    cp "$previous"/candidate/Dockerfile.candidate* "$stage/candidate/"
    python3 - "$stage" "$prior" "$version" <<'PY'
import pathlib, sys
stage, prior, version = pathlib.Path(sys.argv[1]), sys.argv[2], sys.argv[3]
old = f"network-mapper:v{prior}"
source = (stage / "backup/compose.yml").read_text()
assert source.count(old) == 1
(stage / "candidate/compose.yml").write_text(source.replace(old, f"network-mapper:v{version}"))
PY
    docker compose --project-directory "$stack" -p network-mapper -f "$stage/candidate/compose.yml" config -q
    sha256sum -c "$stage/backup/database.sqlite.sha256" "$stage/backup/image.tar.sha256"
    ;;
*)
    exit 2
    ;;
esac
