# shellcheck shell=bash disable=SC2154,SC2034 # run.sh sources it and sets the variables
# The Spotify part of the install test (run.sh --spotify, FEAT-066): the option
# on and off, then a test bundle over the version of main that the branch
# holds (BASE=<commit> takes another one) and back, this version over the bundle,
# and this version without Spotify over the published 0.2.0. There is no
# key and no Soloist, so nothing is announced to Spotify's apps, and the
# service's host network is the one of the test machine.

spotify_settings() { api GET /spotify | jq -c '[.enabled, .receiver.state]'; }
same_settings() { [ "$(spotify_settings)" = "$1" ]; }
volumes() { root docker volume ls --quiet --filter name=motif_spotify | sort | tr '\n' ' '; }
rooms() { api GET /rooms | jq -r '[.items[].name] | sort | join(" ")'; }
health() { root docker inspect --format '{{.State.Health.Status}}' "motif-$1-1"; }
healthy() { [ "$(health "$1")" = healthy ]; }
admin() {
	pi "rm -rf /home/pi/admin && stackadmin -dir /home/pi/admin -username admin -- $setup_admin"
	served_fingerprint >/dev/null
	must "signed in from the second device" sign_in
}

step "without the option there is no Spotify"
same "no volume" "" "$(volumes)"
lacks "no setting" "$(root cat /etc/motif/env)" SPOTIFY
holds "the server says so" "$(spotify_settings)" "[false,"
plain=$(root sh -c 'cd /etc/motif && sha256sum env compose/*')

step "smoke: --spotify"
install 0 "sudo server/install.sh --spotify"
all_healthy 7 || fail "the services are not healthy with Spotify"
within 15 "the server reaches the service, which has no Soloist yet" same_settings '[true,"none"]'
same "its volumes" "motif_spotify-data motif_spotify-run " "$(volumes)"
same "it has no capability, and only the server's user" "[ALL] true 65532:65532 host" \
	"$(root docker inspect --format '{{.HostConfig.CapDrop}} {{.HostConfig.ReadonlyRootfs}} {{.Config.User}} {{.HostConfig.NetworkMode}}' motif-spotify-1)"
lacks "the server does not see the key's folder" "$(root docker inspect --format '{{json .Mounts}}' motif-server-1)" spotify-data
root docker exec motif-spotify-1 sh -c 'echo test-only >/var/lib/motif-spotify/marker'

step "the server without its Spotify service"
root docker stop motif-spotify-1 >/dev/null
root docker restart motif-server-1 >/dev/null
within 90 "the server is healthy" healthy server
must "it answers" sign_in
root docker start motif-spotify-1 >/dev/null
within 60 "the service is back" healthy spotify
within 30 "and the server reaches it" same_settings '[true,"none"]'

step "a backup and an update"
install 0 "sudo server/backup.sh create"
lacks "the backup has nothing of the service" "$(root tar -tf "$output")" spotify
pi 'git commit --quiet --allow-empty -m "the next version"'
install 0 "sudo server/install.sh --yes"
all_healthy 7 || fail "the services are not healthy after the update"
within 15 "the update keeps the experiment" same_settings '[true,"none"]'
must "and what the service stored" root docker exec motif-spotify-1 test -f /var/lib/motif-spotify/marker

step "--no-spotify"
install 0 "sudo server/install.sh --no-spotify"
holds "without a terminal the key stays" "$output" "sudo docker volume rm motif_spotify-data"
same "only its volume is left" "motif_spotify-data " "$(volumes)"
same "the container is gone" "" "$(root docker ps --all --quiet --filter label=com.docker.compose.service=spotify)"
all_healthy || fail "the services are not healthy without Spotify"
holds "the server says so" "$(spotify_settings)" "[false,"
same "the room is still there" "Lounge" "$(rooms)"
pi 'git reset --quiet --hard HEAD~1'
install 0 "sudo server/install.sh --yes"
same "the settings are as if it had never been on" "$plain" "$(root sh -c 'cd /etc/motif && sha256sum env compose/*')"
install 0 "sudo server/install.sh --spotify"
install 0 "printf 'y\n' | script --quiet --return --command 'sudo server/install.sh --no-spotify' /dev/null"
holds "with a terminal it asks" "$output" "Also delete the Spotify key"
same "a yes deletes the key" "" "$(volumes)"

step "uninstalling with Spotify on"
install 0 "sudo server/install.sh --spotify"
root docker compose -p motif down --volumes >/dev/null 2>&1
same "nothing is left" "" "$(root docker volume ls --quiet --filter name=motif_)$(root docker ps --all --quiet)"
root rm -rf /etc/motif /var/backups/motif

base=$(git rev-parse --short=12 --verify "${BASE:-$(git merge-base HEAD origin/main)}^{commit}")
step "the version before the test, $base"
arch=$(go env GOARCH)
rm -f dist/motif-*-spotify-test.*-"$arch".tar
go tool task bundle:spotify-test BUNDLE_ARCH="$arch" ${WEB_DIST:+WEB_DIST="$WEB_DIST"} >"$out/bundle.log" 2>&1 ||
	fail "building the bundle: $(tail -n 40 "$out/bundle.log")"
bundle=$(echo dist/motif-*-spotify-test.*-"$arch".tar)
ok "built $(tail -n 1 "$out/bundle.log")"
rm -rf "$out/base"
(unset GIT_DIR GIT_WORK_TREE GIT_COMMON_DIR GIT_INDEX_FILE # toolchain.sh sets them for this checkout
	git clone --quiet --no-checkout "$out/clone.bundle" "$out/base" && cd "$out/base" && git checkout --quiet --detach "$base" && cd server &&
	flock "$TMPDIR/motif-build.lock" go tool task image:host image:audio) >"$out/base.log" 2>&1 ||
	fail "building the images of $base: $(tail -n 40 "$out/base.log")"
rm -rf "$out/base"
docker save motif-server:local motif-audio:local | root docker load --quiet >/dev/null
for name in server audio; do
	root docker tag "motif-test-prebuilt-$name:local" "motif-test-new-$name:local"
	root docker tag "motif-$name:local" "motif-test-prebuilt-$name:local"
	root docker image rm "motif-$name:local" >/dev/null
done
clone=/home/pi/motif
docker exec --user pi --workdir /home/pi "$machine" sh -ec "
	git -c init.defaultBranch=main -c advice.detachedHead=false clone --quiet clone.bundle '$clone'
	cd '$clone' && git checkout --quiet -B main '$base'
	git config user.name pi && git config user.email pi@example.invalid"
install 0 "sudo server/install.sh"
holds "it is installed" "$(root cat /etc/motif/release)" "commit=$base"
lacks "it knows no Spotify" "$(root cat /etc/motif/env)" SPOTIFY
admin
must "created a room" api POST /rooms '{"name": "Before"}'
speaker "$machine" "$ip" "Speaker beside the server"
old_image=$(root docker inspect --format '{{.Config.Image}} {{.Image}}' motif-server-1)
before=$(root sh -c 'cd /etc/motif && sha256sum env release compose/*')

step "the test bundle over $base"
docker cp --quiet "$bundle" "$machine:/home/pi/bundle.tar"
docker exec --user pi --workdir /home/pi "$machine" tar -xf bundle.tar
previous=$clone
clone=$(root sh -c 'echo /home/pi/motif-*-spotify-test.*')
builds=$(root sh -c 'cat /var/log/motif-test-builds | wc -l')
install 0 "sudo server/install.sh --spotify --yes"
sed -n '/^motif installer/,/^Your music\|^Ports/ s/^/   | /p' <<<"$output"
lacks "it downloads nothing" "$output" "Downloading"
same "it builds nothing" "$builds" "$(root sh -c 'cat /var/log/motif-test-builds | wc -l')"
all_healthy 7 || fail "the services of the bundle are not healthy"
within 15 "the server reaches the service" same_settings '[true,"none"]'
same "the data is there" "Before" "$(rooms)"
within 90 "the speaker beside the server is still connected" api GET "/speakers/$speaker_id/outputs"
must "created a room during the test" api POST /rooms '{"name": "During"}'
root docker exec motif-spotify-1 sh -c 'echo test-only >/var/lib/motif-spotify/marker'
back=$(sed -n 's/^  \(sudo .* --go-back\)$/\1/p' <<<"$output")
[ -n "$back" ] || fail "the output does not say how to go back"

step "back to $base"
install 0 "$back --yes"
all_healthy 4 || fail "the services are not healthy after going back"
same "the image of $base runs" "$old_image" "$(root docker inspect --format '{{.Config.Image}} {{.Image}}' motif-server-1)"
same "the files are those of $base" "$before" "$(root sh -c 'cd /etc/motif && sha256sum env release compose/*')"
must "sign-in works" sign_in
same "the data is the one from before the test" "Before" "$(rooms)"
within 90 "the speaker beside the server is connected" api GET "/speakers/$speaker_id/outputs"
same "the key stays until its owner deletes it" "motif_spotify-data " "$(volumes)"
clone=$previous
install 0 "sudo server/install.sh"
lacks "$base is the installed version" "$output" "This updates"

# The checkout's commit in the clone, with its images in place of those of $base.
this_version() {
	pi "git fetch --quiet /home/pi/clone.bundle HEAD && git -c advice.detachedHead=false checkout --quiet -B main '$commit'"
	for name in server audio; do root docker tag "motif-test-new-$name:local" "motif-test-prebuilt-$name:local"; done
}
database_version() {
	root docker exec motif-db-1 psql --username=motif --dbname=motif --tuples-only --no-align </dev/null \
		--command='SELECT max(version_id) FROM goose_db_version WHERE is_applied' 2>/dev/null
}
newest=$(find migrations -name '[0-9]*.sql' | sed 's/.*\/0*\([0-9]*\)_.*/\1/' | sort -n | tail -n 1)

step "this version over the test bundle"
clone=$(root sh -c 'echo /home/pi/motif-*-spotify-test.*')
install 0 "sudo server/install.sh --spotify --yes"
must "created a room during the test" api POST /rooms '{"name": "During"}'
root docker exec motif-spotify-1 sh -c 'echo test-only >/var/lib/motif-spotify/marker'
clone=$previous
this_version
pi 'git commit --quiet --allow-empty --message "the version after the test"' # the bundle holds this commit
install 0 "sudo server/install.sh --yes"
holds "it is an update" "$output" "This updates"
all_healthy 7 || fail "the services are not healthy after the test version"
same "what was changed during the test stays" "Before During" "$(rooms)"
within 15 "Spotify stays on" same_settings '[true,"none"]'
must "and what the service stored" root docker exec motif-spotify-1 test -f /var/lib/motif-spotify/marker
lacks "it is no test version" "$(root cat /etc/motif/release)" test_version
must "the way back from the test is gone" root test ! -e /etc/motif/before-test
within 90 "the speaker beside the server is still connected" api GET "/speakers/$speaker_id/outputs"

step "the published version 0.2.0"
root docker compose -p motif down --volumes >/dev/null 2>&1
root rm -rf /etc/motif /var/backups/motif "$clone"
docker exec --user pi --workdir /home/pi "$machine" git -c advice.detachedHead=false clone --quiet --depth 1 --branch v0.2.0 https://github.com/KoenigLukas/motif.git "$clone"
pi "git config user.name pi && git config user.email pi@example.invalid"
install 0 "sudo server/install.sh"
holds "it is downloaded" "$output" "Downloading the images"
admin
must "created a room" api POST /rooms '{"name": "Before"}'
old_image=$(root docker inspect --format '{{.Config.Image}} {{.Image}}' motif-server-1)
before=$(root sh -c 'cd /etc/motif && sha256sum env release compose/*')
old_database=$(database_version)
[ "$old_database" -lt "$newest" ] || fail "0.2.0 has the database $old_database already"

step "an update of 0.2.0 that fails after it changed the database"
this_version
pi "sed -i 's/\"healthcheck\"\]/\"no-such-command\"]/' server/deploy/compose/compose.yaml && git commit --quiet --all --message 'a broken version'"
(until [ "$(database_version)" = "$newest" ]; do sleep 1; done) &
changed=$!
install 1 "sudo server/install.sh --yes"
if kill "$changed" 2>/dev/null; then fail "the failed version never changed the database"; fi
holds "it says so" "$output" "The previous version is running again"
all_healthy 4 || fail "the services are not healthy after the failed update"
same "the image of 0.2.0 runs" "$old_image" "$(root docker inspect --format '{{.Config.Image}} {{.Image}}' motif-server-1)"
same "the files are those of 0.2.0" "$before" "$(root sh -c 'cd /etc/motif && sha256sum env release compose/*')"
same "with its database" "$old_database" "$(database_version)"
must "sign-in works" sign_in
same "the data is there" "Before" "$(rooms)"

step "an update of 0.2.0 without Spotify"
pi 'git reset --quiet --hard HEAD~1'
install 0 "sudo server/install.sh --yes"
all_healthy || fail "the services are not healthy after the update"
same "the database is changed" "$newest" "$(database_version)"
must "sign-in works" sign_in
same "the data is there" "Before" "$(rooms)"
lacks "Spotify is not in its settings" "$(root cat /etc/motif/env)" SPOTIFY
same "and has no volume" "" "$(volumes)"
holds "the server says so" "$(spotify_settings)" "[false,"
