#!/usr/bin/env bash
# Run on Linux with Docker Compose. Source only the production functions.
set -euo pipefail
umask 077
test "$#" = 4 || {
    echo "Usage: bash tests/nuc-release-smoke.sh PREVIOUS_VERSION PREVIOUS_IMAGE CANDIDATE_VERSION CANDIDATE_IMAGE" >&2
    exit 2
}
previous_version=$1 previous_image=$2 candidate_version=$3 candidate_image=$4
[[ "$previous_version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ && "$candidate_version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]
test "$previous_version" != "$candidate_version"
repository=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
# shellcheck source=../nuc-release.sh
source "$repository/nuc-release.sh"
prod=$repository
stack=$(mktemp -d "${TMPDIR:-/tmp}/nm-ops.XXXXXX")
prefix=$(basename "$stack" | tr '[:upper:].' '[:lower:]-')
ops="$stack/ops"
mkdir "$ops"
active="$stack/compose.yml"
release_repository=$prefix
release_container="$prefix-live"
release_service=fixture
release_volume="$prefix-live"
recover_volume="$prefix-recovered"
recover_container="$prefix-recovered"
release_url=http://127.0.0.1:8080
token=synthetic-nm-ops-legacy-fixture
password=synthetic-nm-ops-password
running=(docker compose --project-directory "$stack" -p "$prefix")
old_ref="$release_repository:v$previous_version"
new_ref="$release_repository:v$candidate_version"
wrong_ref="$release_repository:v0.0.0"
cleanup() {
    docker rm -f "$release_container" "$recover_container" >/dev/null 2>&1 || true
    docker volume rm "$release_volume" "$recover_volume" >/dev/null 2>&1 || true
    docker image rm "$wrong_ref" "$new_ref" "$old_ref" >/dev/null 2>&1 || true
    rm -rf -- "$stack"
}
trap cleanup EXIT
docker image inspect "$previous_image" "$candidate_image" python:3.14-alpine >/dev/null
git -C "$prod" rev-parse --verify --quiet "refs/tags/v$previous_version^{commit}" >/dev/null
docker image tag "$previous_image" "$old_ref"
docker image tag "$previous_image" "$wrong_ref"
# A minimal unrelated Git fixture proves that the old tag, not HEAD or
# checkout bytes, is used and that mixed LF/CRLF is normalized.
(
    prod="$stack/line-endings"
    mkdir -p "$prod/app/web"
    git -C "$prod" init -q
    fixture_git=(git -C "$prod" -c user.name=fixture -c user.email=fixture@example.invalid -c core.autocrlf=false)
    printf '<title>ancienne</title>\r\n<p>page</p>\n' > "$prod/app/web/index.html"
    "${fixture_git[@]}" add app/web/index.html
    "${fixture_git[@]}" commit -qm old
    "${fixture_git[@]}" tag v0.0.0
    printf '<title>récente</title>\n' > "$prod/app/web/index.html"
    "${fixture_git[@]}" commit -qam new
    label=$(docker image inspect --format '{{ with index .Config.Labels "network-mapper.release.index-sha256" }}{{ . }}{{ end }}' "$wrong_ref")
    if [ -z "$label" ]; then
        expected=$(printf '<title>ancienne</title>\n<p>page</p>\n' | sha256sum | cut -d' ' -f1)
        test "$(release_html_expectation "$wrong_ref")" = "lf:$expected"
    fi
)
sha=$(sha256sum "$repository/app/web/index.html" | cut -d' ' -f1)
printf 'FROM %s\nLABEL network-mapper.release.index-sha256=%s\n' "$candidate_image" "$sha" |
    docker build -q --pull=false -t "$new_ref" - >/dev/null

for volume in "$release_volume" "$recover_volume"; do
    docker volume create "$volume" >/dev/null
    docker run --rm --network none --cap-drop ALL --cap-add CHOWN \
        --mount "type=volume,source=$volume,target=/data" \
        python:3.14-alpine python -c 'import os; os.chown("/data",65534,65534)'
done

create_user() {
    printf '%s\n' "$password" | docker run -i --rm --network none --read-only --cap-drop ALL \
        --user 65534:65534 --mount "type=volume,source=$release_volume,target=/data" \
        -e NM_DATA_DIR=/data "$1" create-user "$2" >/dev/null
}
create_user "$old_ref" recipealice
cat > "$active" <<YAML
services:
  fixture:
    image: $old_ref
    container_name: $release_container
    network_mode: none
    read_only: true
    user: "65534:65534"
    cap_drop: [ALL]
    environment:
      SERVER_ID: "$prefix"
      NM_DATA_DIR: /data
      NM_LISTEN: 127.0.0.1:8080
      NM_INSECURE_LOOPBACK: "1"
      BEARER_TOKEN: "$token"
    volumes:
      - synthetic:/data
volumes:
  synthetic:
    name: "$release_volume"
    external: true
YAML

release_http_runner() {
    docker run -i --rm --read-only --cap-drop ALL --network "container:$release_container" \
        python:3.14-alpine python -I - "$@" "$release_container" "$release_url" "$token"
}

expect_failure() {
    local explanation=$1 status
    shift
    set +e
    (set -e; "$@") >/dev/null 2>&1
    status=$?
    set -e
    if [ "$status" -eq 0 ]; then
        echo "$explanation" >&2
        exit 1
    fi
}

exercise_http() {
    docker run -i --rm --read-only --cap-drop ALL --network "container:$2" \
        python:3.14-alpine python - "$1" "$password" <<'PY'
import csv, gzip, http.cookiejar, io, json, sys, time, urllib.error, urllib.request, uuid, zipfile
phase, password = sys.argv[1:]
base = "http://127.0.0.1:8080/api/v1"
client = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
trip_ids = {key: str(uuid.uuid5(uuid.NAMESPACE_OID, "nm-ops-smoke-"+key)) for key in ("keep", "remove", "new")}
device = "f7da3aac-5237-40ef-9ca1-efbf4719f401"

def request(method, path, data=None, status=200, json_content=True, mobile=False, token=None):
    headers = {"X-Network-Mapper-Web":"1", "X-Device-Id":device, "Accept-Encoding":"gzip"}
    if mobile:
        del headers["X-Network-Mapper-Web"]
    if token:
        headers["Authorization"] = "Bearer "+token
    if data is not None:
        headers["Content-Type"] = "application/json" if json_content else "application/zip"
        if json_content:
            data = json.dumps(data).encode()
    req = urllib.request.Request(base+path, data=data, headers=headers, method=method)
    try:
        with client.open(req, timeout=10) as response:
            assert response.status == status, (method, path.split("?")[0], response.status)
            raw = response.read()
            if response.headers.get("Content-Encoding") == "gzip":
                raw = gzip.decompress(raw)
            return json.loads(raw) if response.headers.get("Content-Type", "").startswith("application/json") else raw
    except urllib.error.HTTPError as error:
        assert error.code == status, (method, path.split("?")[0], error.code)

def archive(key):
    start = (int(time.time())//86400*86400-86400)*1000
    raw = io.BytesIO()
    with zipfile.ZipFile(raw, "w") as z:
        z.writestr("session-1/metadata.json", json.dumps(
            {"formatVersion":1,"uuid":trip_ids[key],"id":1,"status":"completed",
             "startedUtcMs":start,"endedUtcMs":start+12000,"profile":{"device":"Synthetic recipe"}}))
        text = io.StringIO()
        writer = csv.writer(text)
        writer.writerow(["id","utcMs","elapsedNanos","kind","json"])
        for i in range(13):
            writer.writerow([i+1,start+1000*i,i*1000000000,"sample",json.dumps(
                {"status":"online","accuracy":5,"operator":"50501","latitude":-36.5,"longitude":134.0+.00002*i})])
        z.writestr("session-1/observations.csv", text.getvalue())
    return raw.getvalue()

request("POST", "/auth/login", {"username":"recipealice","password":password})
settings = "/community/settings"
prefs = "/map/preferences"
changed_prefs = {"indicator":"quality","missingStyle":"hatched"}
if phase == "seed":
    for key in ("keep","remove"):
        request("POST","/trips",archive(key),201,False)
elif phase == "change":
    request("POST","/trips",archive("new"),201,False)
    request("DELETE","/trips/"+trip_ids["remove"],{"confirm":True},204)
    request("PUT",prefs,changed_prefs)
    thresholds = request("GET",settings)["thresholds"]
    request("PUT",settings,{"action":"enable","expectedThresholds":thresholds})
else:
    before = phase == "backup"
    token = request("POST","/auth/login",{"username":"recipealice","password":password},mobile=True)["token"]
    response = request("GET","/sync",token=token)
    assert response["version"] == 1 and not response["hasMore"]
    live = {c["uuid"] for c in response["changes"] if not c["deleted"]}
    tombstones = {c["uuid"] for c in response["changes"] if c["deleted"]}
    assert live == {trip_ids["keep"],trip_ids["remove" if before else "new"]}
    assert tombstones == (set() if before else {trip_ids["remove"]})
    assert all(c["archiveBytes"] > 0 and c["unpackedBytes"] > 0 for c in response["changes"] if not c["deleted"])
    with zipfile.ZipFile(io.BytesIO(request("GET","/trips/"+trip_ids["keep"]+"/archive",token=token))) as archive_file:
        assert archive_file.testzip() is None
        assert set(archive_file.namelist()) == {"session-1/metadata.json","session-1/observations.csv"}
    current_prefs = request("GET",prefs)
    expect = {"indicator":"cumulative","missingStyle":"gray"} if before else changed_prefs
    assert all(current_prefs[k] == v for k,v in expect.items())
    assert request("GET",settings)["enabled"] == (not before)
    request("POST","/auth/login",{"username":"recipebob","password":password},status=401 if before else 200)
    if not before:
        assert not request("GET",settings)["enabled"]
    print(phase, "archive, tombstone, settings, accounts and consent verified")
PY
}

verify_restore_compose "$active" "$old_ref"
"${running[@]}" -f "$active" up -d --no-deps --no-build --pull never "$release_service"
check_release "$previous_version"
exercise_http seed "$release_container"

pending="$ops/pending"
mkdir "$pending"
install -m 0600 "$active" "$pending/compose.yml"
printf '%s\n' "$old_ref" > "$pending/image-ref"
docker image inspect --format '{{.Id}}' "$old_ref" > "$pending/image-id"
snapshot > "$pending/database.sqlite"
(cd "$pending"; sha256sum database.sqlite compose.yml image-ref image-id > backup.sha256)
mkdir "$ops/rollback"
touch "$ops/rollback/rotation-probe"
replace_ops_snapshot "$pending" "$ops/rollback"
test -f "$pending/rotation-probe"
test ! -e "$ops/rollback/rotation-probe"
verify_backup
# A historical checksum list must cover the three files needed for recovery.
mv "$ops/rollback/backup.sha256" "$stack/modern-checksums"
(cd "$ops/rollback"; sha256sum image-id > SHA256SUMS)
expect_failure "An incomplete historical backup manifest was accepted" verify_backup
(cd "$ops/rollback"; sha256sum database.sqlite compose.yml image-id > SHA256SUMS)
verify_backup
test "$(read_rollback_ref)" = "$old_ref"
rm "$ops/rollback/SHA256SUMS"
mv "$stack/modern-checksums" "$ops/rollback/backup.sha256"

docker run -i --rm --network none --read-only --cap-drop ALL --user 65534:65534 \
    --mount "type=volume,source=$recover_volume,target=/data" python:3.14-alpine \
    python -c 'import pathlib,sqlite3,sys; p=pathlib.Path("/data/network-mapper.sqlite"); p.write_bytes(sys.stdin.buffer.read()); db=sqlite3.connect(p); assert db.execute("pragma quick_check").fetchone()==("ok",); assert db.execute("pragma foreign_key_check").fetchone() is None' \
    < "$ops/rollback/database.sqlite"
docker run -d --network none --read-only --cap-drop ALL --name "$recover_container" --user 65534:65534 \
    --mount "type=volume,source=$recover_volume,target=/data" -e "SERVER_ID=$prefix" -e NM_DATA_DIR=/data \
    -e NM_LISTEN=127.0.0.1:8080 -e NM_INSECURE_LOOPBACK=1 -e "BEARER_TOKEN=$token" "$old_ref" >/dev/null
(release_container=$recover_container; check_release "$previous_version")
exercise_http backup "$recover_container"

render_compose "$active" "$stack/new-compose.yml" "$old_ref" "$new_ref" ""
verify_restore_compose "$stack/new-compose.yml" "$new_ref"
install_compose "$stack/new-compose.yml"
"${running[@]}" -f "$active" up -d --no-deps --no-build --pull never "$release_service"
check_release "$candidate_version"
create_user "$new_ref" recipebob
exercise_http change "$release_container"
lock_release
expect_failure "A competing operator acquired the lock" lock_release
cp "$ops/rollback/backup.sha256" "$stack/verified-backup-manifest"
sed -i '/  compose.yml$/d' "$ops/rollback/backup.sha256"
expect_failure "An incomplete backup manifest was accepted" manual_restore
mv "$stack/verified-backup-manifest" "$ops/rollback/backup.sha256"
manual_restore
exercise_http rollback "$release_container"
check_release "$previous_version"
expect_failure "The wrong tag was accepted for the same image ID" check_release 0.0.0
expect_failure "The wrong version was accepted for resumption" resume_release 0.0.0
cp "$ops/forward/compose.yml" "$stack/verified-forward"
printf '\n# modified\n' >> "$ops/forward/compose.yml"
expect_failure "Damaged resumption configuration was accepted" resume_release "$candidate_version"
mv "$stack/verified-forward" "$ops/forward/compose.yml"
cp "$ops/forward/forward.sha256" "$stack/verified-forward-manifest"
sed -i '/  compose.yml$/d' "$ops/forward/forward.sha256"
expect_failure "An incomplete resumption manifest was accepted" resume_release "$candidate_version"
mv "$stack/verified-forward-manifest" "$ops/forward/forward.sha256"
cp -R "$ops/rollback" "$stack/rotated"
replace_ops_snapshot "$stack/rotated" "$ops/rollback"
expect_failure "Prerecorded resumption survived a newer backup rotation" resume_release "$candidate_version"
replace_ops_snapshot "$stack/rotated" "$ops/rollback"
resume_release "$candidate_version"
test ! -e "$ops/forward"
exercise_http resume "$release_container"
echo "Fresh start, coherent backup, live rollback, forward recovery and isolated routes passed"
