#!/bin/bash
# The steps of the node package's lifecycle test (ADR 0121). run.sh copies this
# file and the packages into /pkg of a container with systemd and runs it there
# as root; it is not for a real machine. Every step runs, whatever failed
# before it, and prints one PASS or FAIL line; the exit code is 1 on any FAIL.
#
#   steps.sh ARM64_DEB PREV_DEB NEW_DEB PREV_VERSION NEW_VERSION
set -u
export LC_ALL=C DEBIAN_FRONTEND=noninteractive SYSTEMD_PAGER='' SYSTEMD_COLORS=0

ARM64_DEB=$1 PREV_DEB=$2 NEW_DEB=$3 PREV_VERSION=$4 NEW_VERSION=$5

UNIT=motif-node.service
STATE=/var/lib/motif-node
KEY=$STATE/node.key
CONFIG=/etc/motif/motif-node.yaml
UNITS=/usr/lib/systemd/system
WANTS=/etc/systemd/system/multi-user.target.wants/$UNIT
DROPINS="bluetooth bluealsa bluealsa-aplay snapclient"

# systemd-analyze security, exposure times ten: the measured value. AF_BLUETOOTH
# for the covers (ADR 0125) is the last step up; another one needs its reason too.
MAX_EXPOSURE=18

# --- The harness -----------------------------------------------------------

now_ms() { echo $((${EPOCHREALTIME/./} / 1000)); }

seconds() { printf '%d.%d' $(($1 / 1000)) $(($1 % 1000 / 100)); }

STEP='' STEP_START=0 REASONS=() NOTES=() FAILED=()

begin() {
	STEP=$1 REASONS=() NOTES=()
	STEP_START=$(now_ms)
}

bad() { REASONS+=("$1"); }

# note <text>: a measured value for the step's line.
note() { NOTES+=("$1"); }

# expect <what must hold> <command...>
expect() {
	local what=$1
	shift
	"$@" >/dev/null 2>&1 || bad "not true: $what"
}

# refute <what must not hold> <command...>
refute() {
	local what=$1
	shift
	! "$@" >/dev/null 2>&1 || bad "$what"
}

# same <what> <got> <want>
same() {
	[ "$2" = "$3" ] || bad "$1 is \"$2\", want \"$3\""
}

# wait_for <seconds> <command...>: polls the condition until the deadline.
wait_for() {
	local deadline=$(($(now_ms) + $1 * 1000))
	shift
	until "$@" >/dev/null 2>&1; do
		[ "$(now_ms)" -lt "$deadline" ] || return 1
		sleep 0.1
	done
}

join() {
	local text
	text=$(printf '%s; ' "$@")
	echo "${text%; }"
}

end() {
	local took
	took=$(seconds $(($(now_ms) - STEP_START)))
	if [ ${#REASONS[@]} -eq 0 ]; then
		echo "PASS $STEP ($took s)${NOTES[0]+: $(join "${NOTES[@]}")}"
		return
	fi
	FAILED+=("$STEP")
	echo "FAIL $STEP ($took s): $(join "${REASONS[@]}")${NOTES[0]+ [$(join "${NOTES[@]}")]}"
	journalctl -u "$UNIT" -n 15 --no-pager -o short-monotonic 2>/dev/null | sed 's/^/     | /'
	journalctl -u bluetooth.service -u bluealsa.service -n 15 --no-pager -o short-monotonic 2>/dev/null | sed 's/^/     | /'
}

# --- What systemd and dpkg say ---------------------------------------------

prop() { systemctl show -P "$2" "$1"; }

is_active() { [ "$(prop "$1" ActiveState)" = active ]; }

main_pid() { prop "$UNIT" MainPID; }

# gone <pid>: no such process, or only its zombie.
gone() {
	local stat
	stat=$(cat "/proc/$1/stat" 2>/dev/null) || return 0
	stat=${stat##*) }
	[ "${stat%% *}" = Z ]
}

# replaced <old pid>: the service is active again with another main process.
replaced() { is_active "$UNIT" && new_process "$1"; }

# new_process <old pid>: systemd has started another main process.
new_process() { [ "$(main_pid)" != "$1" ] && [ "$(main_pid)" != 0 ]; }

# exec_start <unit>: the command line systemd would run.
exec_start() { prop "$1.service" ExecStart | sed -n 's/.*argv\[\]=\(.*\) ; ignore_errors=.*/\1/p'; }

sum() { sha256sum "$1" 2>/dev/null | cut -d' ' -f1; }

installed_version() { dpkg-query -W -f '${db:Status-Status} ${Version}' motif-node 2>/dev/null; }

# run_apt <arguments...>: apt-get as an unattended upgrade must call it: the
# README names the option. Its output goes to APT_OUT.
APT_OUT=''
run_apt() { APT_OUT=$(apt-get -y -q -o Dpkg::Options::=--force-confold "$@" 2>&1 </dev/null); }

# apt <arguments...>: an apt-get run that must succeed without a complaint of
# our maintainer scripts.
apt() {
	if ! run_apt "$@"; then
		bad "apt-get $* failed: $(echo "$APT_OUT" | tail -n 5 | tr '\n' ' ')"
	elif echo "$APT_OUT" | grep -q '^motif-node: could not'; then
		bad "apt-get $*: $(echo "$APT_OUT" | grep '^motif-node: could not' | tr '\n' ' ')"
	fi
}

# repack <deb> <new deb> <commands>: a changed copy; the commands run in the
# unpacked package.
repack() {
	rm -rf /tmp/repack
	if ! { dpkg-deb -R "$1" /tmp/repack && (cd /tmp/repack && eval "$3") && dpkg-deb -b /tmp/repack "$2" >/dev/null; }; then
		bad "could not repack $1 as $2"
	fi
	rm -rf /tmp/repack
}

tls_answers() {
	openssl s_client -connect 127.0.0.1:18000 </dev/null 2>/dev/null | grep -q 'BEGIN CERTIFICATE'
}

# start_stand_in: a process in the service's cgroup in place of the media
# client, which the agent starts only for a paired node with a session. It
# ignores what a polite stop would send. Sets STAND_IN.
start_stand_in() {
	local procs
	procs=/sys/fs/cgroup$(prop "$UNIT" ControlGroup)/cgroup.procs
	# The subshell expands its own variables.
	# shellcheck disable=SC2016
	setsid sh -c 'trap "" TERM HUP INT; echo $$ >"$1" && exec sleep 300' sh "$procs" >/dev/null 2>&1 &
	STAND_IN=$!
	disown "$STAND_IN" # no job message when it is killed
	wait_for 5 grep -qx "$STAND_IN" "$procs" || bad "the stand-in media client did not enter the service's cgroup"
}

# --- The steps ---------------------------------------------------------------

check_arm64_package() {
	begin "1 arm64 package"
	local got want out
	same architecture "$(dpkg-deb -f "$ARM64_DEB" Architecture)" arm64
	want=$(
		cat <<-'EOF'
			-rw-r--r-- root/root ./etc/motif/motif-node.yaml
			-rw-r--r-- root/root ./usr/lib/systemd/system/bluealsa-aplay.service.d/50-motif-node.conf
			-rw-r--r-- root/root ./usr/lib/systemd/system/bluealsa.service.d/50-motif-node.conf
			-rw-r--r-- root/root ./usr/lib/systemd/system/bluetooth.service.d/50-motif-node.conf
			-rw-r--r-- root/root ./usr/lib/systemd/system/motif-node.service
			-rw-r--r-- root/root ./usr/lib/systemd/system/snapclient.service.d/50-motif-node.conf
			-rw-r--r-- root/root ./usr/lib/sysusers.d/motif-node.conf
			-rw-r--r-- root/root ./usr/lib/tmpfiles.d/motif-node.conf
			-rw-r--r-- root/root ./usr/share/doc/motif-node/THIRD_PARTY_NOTICES
			-rw-r--r-- root/root ./usr/share/doc/motif-node/changelog.gz
			-rw-r--r-- root/root ./usr/share/doc/motif-node/copyright
			-rw-r--r-- root/root ./usr/share/lintian/overrides/motif-node
			-rw-r--r-- root/root ./usr/share/motif-node/bluetooth-main.conf
			-rw-r--r-- root/root ./usr/share/motif-node/motif-node.yaml
			-rwxr-xr-x root/root ./usr/bin/motif-node
			-rwxr-xr-x root/root ./usr/libexec/motif-node/go-back
			-rwxr-xr-x root/root ./usr/sbin/motif-node-setup
		EOF
	)
	got=$(dpkg-deb -c "$ARM64_DEB" | awk '$1 !~ /^d/ {print $1, $2, $6}' | sort)
	[ "$got" = "$want" ] || bad "content differs: $(diff <(echo "$want") <(echo "$got") | grep '^[<>]' | tr '\n' ' ')"
	got=$(dpkg-deb -c "$ARM64_DEB" | awk '$1 ~ /^d/ && ($1 != "drwxr-xr-x" || $2 != "root/root")')
	same "directories with other modes or owners" "$got" ""
	same conffiles "$(dpkg-deb -I "$ARM64_DEB" conffiles | grep -v '^$')" "$CONFIG"
	same dependencies "$(dpkg-deb -f "$ARM64_DEB" Depends)" \
		"systemd (>= 254), init-system-helpers, bluez (>= 5.82), bluez-alsa-utils (>= 4.3.1), bluez-alsa-utils (<< 4.4~), snapclient (>= 0.31.0), snapclient (<< 0.31.1~)"
	if ! wait "$LINTIAN"; then
		out=$(cat /tmp/lintian.out)
		bad "lintian: $(echo "$out" | grep '^E:' | tr '\n' ' ' | grep . || echo "$out" | tail -n 3)"
	fi
	note "lintian warnings: $(grep -c '^W:' /tmp/lintian.out)"
	end
}

BLUEZ_CONF_SUM=''

# warns_of_input: the last apt run warned of a paired keyboard or mouse.
warns_of_input() { grep -q '^motif-node: WARNING: a Bluetooth keyboard or mouse' <<<"$APT_OUT"; }

# pair_device <service UUID>: a device as BlueZ stores it once it is paired.
pair_device() {
	mkdir -p "$PAIRED"
	printf '[General]\nName=Test\nServices=0000110a-0000-1000-8000-00805f9b34fb;%s;\n\n[LinkKey]\nKey=00\n' "$1" >"$PAIRED/info"
}
PAIRED=/var/lib/bluetooth/02:00:00:00:00:01/02:00:00:00:00:02

check_fresh_install() {
	begin "3 fresh install"
	local u out
	# On a device these two may run already; the package must end them.
	for u in snapclient bluealsa-aplay; do
		systemctl start "$u.service" >/dev/null 2>&1
		is_active "$u.service" || note "$u.service does not run here before the install either"
	done
	systemctl start bluealsa.service >/dev/null 2>&1
	BLUEZ_CONF_SUM=$(sum /etc/bluetooth/main.conf)
	expect "/etc/bluetooth/main.conf exists before the install" test -n "$BLUEZ_CONF_SUM"

	pair_device 00001124-0000-1000-8000-00805f9b34fb
	apt install "$PREV_DEB"
	expect "the install warns of a paired Bluetooth keyboard" warns_of_input
	pair_device 0000110e-0000-1000-8000-00805f9b34fb
	apt install --reinstall "$PREV_DEB"
	refute "the install warns of a keyboard when only a phone is paired" warns_of_input
	rm -r "${PAIRED%/*}"
	same "package status" "$(installed_version)" "installed $PREV_VERSION"
	same "$UNIT enablement" "$(systemctl is-enabled "$UNIT" 2>&1)" enabled
	expect "$UNIT is wanted at boot" test -L "$WANTS"
	systemctl start "$UNIT" >/dev/null 2>&1
	same "$UNIT without an identity" "$(prop "$UNIT" ActiveState)" inactive
	same "$UNIT condition without an identity" "$(prop "$UNIT" ConditionResult)" no
	same "restarts of $UNIT without an identity" "$(prop "$UNIT" NRestarts)" 0
	# A setup that succeeds and leaves no identity where the service looks.
	# The fake is not in /tmp, which is mounted noexec.
	mkdir /opt/fake
	printf '#!/bin/sh\nexit 0\n' >/opt/fake/runuser
	chmod +x /opt/fake/runuser
	if out=$(PATH=/opt/fake:$PATH timeout 30 motif-node-setup 2>&1); then
		bad "motif-node-setup succeeds with the service inactive"
	fi
	expect "motif-node-setup says that the service is not active and why" \
		grep -qz 'is not active.*no identity in /var/lib/motif-node' <<<"$out"
	rm -r /opt/fake
	for u in snapclient bluealsa-aplay; do
		same "$u.service after the install" "$(prop "$u.service" ActiveState)" inactive
		systemctl start "$u.service" >/dev/null 2>&1
		same "$u.service after a start" "$(prop "$u.service" ActiveState)" inactive
		same "$u.service condition" "$(prop "$u.service" ConditionResult)" no
		same "$u.service enablement (nothing is masked)" "$(systemctl is-enabled "$u.service" 2>&1)" enabled
	done
	same "bluetoothd's command" "$(exec_start bluetooth)" \
		"/usr/libexec/bluetooth/bluetoothd --noplugin=input,network,hog,sap,midi --configfile=/usr/share/motif-node/bluetooth-main.conf"
	same "bluealsa's command" "$(exec_start bluealsa)" "/usr/bin/bluealsa -S -p a2dp-sink"
	# The distribution's packages still have the programs the drop-ins name.
	for u in bluetooth bluealsa; do
		expect "$(exec_start "$u" | cut -d' ' -f1) exists" test -x "$(exec_start "$u" | cut -d' ' -f1)"
	done
	if is_active bluealsa.service; then
		same "the running bluealsa" "$(tr '\0' ' ' <"/proc/$(prop bluealsa.service MainPID)/cmdline")" "/usr/bin/bluealsa -S -p a2dp-sink "
	else
		note "bluealsa does not run without a Bluetooth controller"
	fi
	same "checksum of /etc/bluetooth/main.conf" "$(sum /etc/bluetooth/main.conf)" "$BLUEZ_CONF_SUM"
	end
}

# Needs the installed package: verify looks for the programs of ExecStart.
check_unit_files() {
	begin "2 unit and drop-ins"
	local out u
	local files=("$UNITS/$UNIT")
	for u in $DROPINS; do files+=("$UNITS/$u.service"); done
	out=$(systemd-analyze verify --man=no "${files[@]}" 2>&1)
	# Lines about units of the distribution are not ours.
	out=$(echo "$out" | grep motif-node)
	same "systemd-analyze verify" "$out" ""
	if ! out=$(systemd-analyze security --offline=yes --threshold=$MAX_EXPOSURE --no-pager "$UNITS/$UNIT" 2>&1); then
		bad "systemd-analyze security is above $MAX_EXPOSURE (exposure times ten)"
	fi
	# The sound core comes first, so char-alsa is known (systemd keeps the
	# device list of the start), and the agent starts without it as well.
	expect "$UNIT wants modprobe@snd.service" grep -qw modprobe@snd.service <<<"$(prop "$UNIT" Wants)"
	expect "$UNIT starts after modprobe@snd.service" grep -qw modprobe@snd.service <<<"$(prop "$UNIT" After)"
	grep -q ' alsa$' /proc/devices || note "this kernel has no ALSA"
	note "$(echo "$out" | grep -o 'Overall exposure level.*: [0-9.]*' | sed 's/.*: /exposure /')"
	end
}

check_identity_and_sandbox() {
	begin "4 identity and sandbox"
	local pid status dir uid start took
	local activation=/usr/share/dbus-1/system-services/org.bluez.service
	# Nothing listens on port 9, so setup goes on until the timeout ends it.
	timeout 4 motif-node-setup -server https://127.0.0.1:9 >/tmp/setup.log 2>&1
	status=$?
	same "status of motif-node-setup under a timeout" "$status" 124
	expect "$KEY exists" test -s "$KEY"
	same "mode and owner of node.key" "$(stat -c '%a %U:%G' "$KEY" 2>&1)" "600 motif-node:motif-node"
	same "mode and owner of $STATE" "$(stat -c '%a %U:%G' "$STATE" 2>&1)" "700 motif-node:motif-node"

	# Type=notify: active means the agent reported itself ready.
	wait_for 15 is_active "$UNIT" || bad "$UNIT is $(prop "$UNIT" ActiveState) after the setup"
	same "service type" "$(prop "$UNIT" Type)" notify
	wait_for 5 tls_answers || bad "port 18000 does not answer TLS"

	# The container has no Bluetooth controller, so systemd never starts BlueZ
	# and D-Bus answers a call to it only after a long wait. The agent must not
	# make that call.
	refute "the engine's kernel has a Bluetooth controller; the start is not measured without one" \
		test -e /sys/class/bluetooth/hci0
	cp /opt/bluez-activation/org.bluez.service "$activation"
	busctl call org.freedesktop.DBus / org.freedesktop.DBus ReloadConfig >/dev/null
	expect "D-Bus can activate BlueZ" sh -c 'busctl --activatable list | grep -q "^org\.bluez "'
	start=$(now_ms)
	systemctl restart "$UNIT"
	took=$(($(now_ms) - start))
	note "restarted without a Bluetooth controller in $(seconds $took) s"
	[ "$took" -le 3000 ] || bad "a restart without a Bluetooth controller took $(seconds $took) s, want at most 3 s"
	rm -f "$activation"
	busctl call org.freedesktop.DBus / org.freedesktop.DBus ReloadConfig >/dev/null

	pid=$(main_pid)
	if [ "$pid" = 0 ]; then
		bad "no main process to look at"
		end
		return
	fi
	uid=$(id -u motif-node)
	same "user IDs of the process" "$(awk '/^Uid:/ {print $2, $3, $4, $5}' "/proc/$pid/status")" "$uid $uid $uid $uid"
	same "capabilities of the process" \
		"$(awk '/^Cap/ && $2 !~ /^0+$/ {print}' "/proc/$pid/status")" ""
	same NoNewPrivs "$(awk '/^NoNewPrivs:/ {print $2}' "/proc/$pid/status")" 1
	same "Seccomp mode" "$(awk '/^Seccomp:/ {print $2}' "/proc/$pid/status")" 2

	# As root in the service's mount namespace, so only the read-only mounts
	# are in the way and not the file modes.
	in_mounts() { nsenter -t "$pid" -m -- "$@"; }
	for dir in / /etc /etc/motif /usr/bin /usr/lib/systemd/system /var/lib /var/log /var/cache /opt /srv /boot /run /home /root; do
		[ -d "$dir" ] || continue
		if in_mounts touch "$dir/motif-probe" 2>/dev/null; then
			bad "the service can write to $dir"
			in_mounts rm -f "$dir/motif-probe"
		fi
	done
	expect "the service can write to $STATE" \
		nsenter -t "$pid" -m -- setpriv --reuid=motif-node --regid=motif-node --clear-groups touch "$STATE/motif-probe"
	rm -f "$STATE/motif-probe"
	in_mounts touch /tmp/motif-probe
	refute "the service's /tmp is the system's" test -e /tmp/motif-probe
	in_mounts rm -f /tmp/motif-probe
	end
}

check_watchdog_and_crash() {
	begin "5 watchdog and crash"
	local pid start took dropin=/run/systemd/system/$UNIT.d

	# A hang without a session: the last ping holds for 15 s at most.
	wait_for 15 is_active "$UNIT" || bad "$UNIT is not active before the hang"
	pid=$(main_pid)
	if [ "$pid" != 0 ]; then
		start_stand_in
		start=$(now_ms)
		kill -STOP "$pid"
		if wait_for 30 gone "$pid"; then
			took=$(($(now_ms) - start))
			note "hung agent killed after $(seconds $took) s"
			[ "$took" -le 17000 ] || bad "the hung agent was killed after $(seconds $took) s, want at most 15 s and a margin of 2 s"
		else
			bad "the hung agent still runs after 30 s"
			kill -KILL "$pid"
		fi
		wait_for 2 gone "$STAND_IN" || bad "a media client survives the hung agent"
		wait_for 10 replaced "$pid" || bad "no new process after the hang"
	fi

	# A hang with 2 s of authority left. The agent gets authority only from a
	# server, so a stand-in for it sends the same message once and hangs.
	mkdir -p "$dropin"
	cat >"$dropin/test.conf" <<-'EOF'
		[Service]
		NotifyAccess=all
		ExecStart=
		ExecStart=/bin/sh -c 'trap "" TERM ABRT; systemd-notify --ready; systemd-notify WATCHDOG=1 WATCHDOG_USEC=2000000; exec sleep 300'
	EOF
	systemctl daemon-reload
	systemctl restart "$UNIT"
	pid=$(main_pid)
	if wait_for 1 short_watchdog; then
		start=$(now_ms)
		start_stand_in
		wait_for 10 gone "$pid" || bad "the hung agent outlives its authority by 10 s"
		wait_for 2 gone "$STAND_IN" || bad "a media client survives the hung agent without authority"
		took=$(($(now_ms) - start))
		note "2 s before the end of authority: client gone after $(seconds $took) s"
		[ "$took" -le 4000 ] || bad "the media client was gone $(seconds $took) s after the last ping, want 2 s and a margin of 2 s"
	else
		bad "systemd does not take the shorter watchdog period: $(prop "$UNIT" WatchdogUSec)"
	fi
	rm -r "$dropin"
	systemctl daemon-reload
	systemctl restart "$UNIT"
	same "watchdog period after the restart" "$(prop "$UNIT" WatchdogUSec)" 15s

	# A crash.
	pid=$(main_pid)
	if [ "$pid" != 0 ]; then
		start_stand_in
		start=$(now_ms)
		kill -KILL "$pid"
		wait_for 2 gone "$STAND_IN" || bad "a media client survives the crashed agent"
		if wait_for 10 new_process "$pid"; then
			took=$(($(now_ms) - start))
			note "new process $(seconds $took) s after a crash"
			{ [ "$took" -ge 900 ] && [ "$took" -le 4000 ]; } ||
				bad "the new process came $(seconds $took) s after the crash, want about 1 s"
			wait_for 15 is_active "$UNIT" || bad "the new process does not become ready"
		else
			bad "no new process after a crash"
		fi
	else
		bad "no main process to crash"
	fi
	kill -KILL "$STAND_IN" 2>/dev/null

	# An exit with status 0 that nobody asked systemd for, and a stop.
	pid=$(main_pid)
	kill -TERM "$pid"
	wait_for 20 replaced "$pid" || bad "no new process after an unexpected clean exit"
	systemctl stop "$UNIT"
	sleep 4 # more than the next delay
	same "$UNIT after a stop" "$(prop "$UNIT" ActiveState)" inactive
	systemctl start "$UNIT"
	end
}

short_watchdog() { [ "$(prop "$UNIT" WatchdogUSec)" = 2s ]; }

# restart_delays <journal cursor>: milliseconds from each failure to the
# restart systemd scheduled for it, one per line.
restart_delays() {
	journalctl -u "$UNIT" --after-cursor="$1" -o short-unix --no-pager |
		awk '/Failed with result/ {failed = $1} /Scheduled restart job/ && failed {printf "%d\n", ($1 - failed) * 1000; failed = 0}'
}

has_delays() { [ "$(restart_delays "$1" | wc -l)" -ge "$2" ]; }

check_broken_config() {
	begin "6 broken configuration"
	local cursor delays previous=0 d pid start took
	cp -p "$CONFIG" /tmp/config.saved
	cursor=$(journalctl -n 0 --show-cursor | sed -n 's/^-- cursor: //p')
	echo 'node_api: [broken' >"$CONFIG"
	systemctl restart --no-block "$UNIT"
	wait_for 20 has_delays "$cursor" 3 || bad "fewer than 3 restarts within 20 s"
	mapfile -t delays < <(restart_delays "$cursor" | head -n 3)
	for d in "${delays[@]}"; do
		# Doubling, less some room for a busy machine.
		[ "$d" -ge 950 ] || bad "a restart after only $d ms"
		[ $((d * 10)) -ge $((previous * 15)) ] || bad "the delay does not grow: $previous ms, then $d ms"
		previous=$d
	done
	note "delays ${delays[*]} ms"
	same "largest delay" "$(prop "$UNIT" RestartMaxDelayUSec)" 10s
	cat /tmp/config.saved >"$CONFIG"
	# The next delay is 10 s, and systemd still counts from there when the
	# repaired agent crashes.
	wait_for 25 is_active "$UNIT" || bad "the service does not recover after the repair"
	pid=$(main_pid)
	start=$(now_ms)
	kill -KILL "$pid"
	wait_for 20 replaced "$pid" || bad "no new process after a crash"
	took=$(($(now_ms) - start))
	note "new process $(seconds $took) s after a crash that follows many restarts"
	[ "$took" -le 14000 ] || bad "a crash after many restarts costs $(seconds $took) s, want at most 10 s and a margin of 4 s"
	end
}

running_binary_version() { "/proc/$(main_pid)/exe" version 2>/dev/null | cut -d' ' -f2; }

PREVIOUS=/var/lib/motif-node-previous

# shipped_config: the checksum by which dpkg tells an edited configuration.
shipped_config() { dpkg-query -W -f '${Conffiles}' motif-node | awk -v file="$CONFIG" '$1 == file { print $2 }'; }

# went_back: the previous version is installed, and its folder is gone.
went_back() { [ "$(installed_version)" = "installed $PREV_VERSION" ] && [ ! -e $PREVIOUS ]; }

# way_back_ended: go-back has ended, so dpkg is free for the next package.
way_back_ended() { [[ "$(prop motif-node-go-back.service ActiveState)" =~ ^(inactive|failed)$ ]]; }

# goes_back <broken deb> <what it replaces>: installs a version that does not
# start and spoils the state; everything returns to what it was.
goes_back() {
	local key config shipped start
	key=$(sum "$KEY")
	config=$(sum "$CONFIG")
	shipped=$(shipped_config)
	echo kept >$STATE/kept
	chown motif-node: $STATE/kept
	start=$(now_ms)
	run_apt install "$1" || bad "a version that does not start leaves dpkg with an error"
	expect "the upgrade from $2 says that the new version does not start" grep -q '^motif-node: could not start' <<<"$APT_OUT"
	expect "the upgrade says that $2 comes back" grep -q "^motif-node: version $PREV_VERSION comes back by itself" <<<"$APT_OUT"
	wait_for 60 went_back || bad "$2 did not come back: $(journalctl -u motif-node-go-back -n 20 --no-pager -o cat | tr '\n' ' ')"
	wait_for 20 is_active "$UNIT" || bad "$UNIT is not active after going back to $2"
	wait_for 60 way_back_ended || bad "motif-node-go-back.service still runs after going back to $2"
	note "$2 back after $(seconds $(($(now_ms) - start))) s"
	same "running version after going back to $2" "$(running_binary_version)" "$PREV_VERSION"
	same "checksum of node.key after going back to $2" "$(sum "$KEY")" "$key"
	same "state after going back to $2" "$(cat $STATE/kept)" kept
	same "checksum of the configuration after going back to $2" "$(sum "$CONFIG")" "$config"
	same "checksum of the shipped configuration in dpkg's records" "$(shipped_config)" "$shipped"
	same "dpkg's check of the files of $2" "$(dpkg --verify motif-node | grep -v " c $CONFIG")" ""
	rm $STATE/kept
}

check_failed_upgrade() {
	begin "7 failed upgrade"
	local key pid failing=/pkg/failing.deb broken=/pkg/broken.deb older=/pkg/older.deb
	repack "$NEW_DEB" $failing 'printf "#!/bin/sh\nexit 1\n" >DEBIAN/preinst && chmod 755 DEBIAN/preinst'
	repack "$NEW_DEB" $broken 'sed -i "s/^Version:.*/Version: 0.0.3/" DEBIAN/control && printf "#!/bin/sh\necho spoiled >/var/lib/motif-node/kept\nexit 1\n" >usr/bin/motif-node'
	# As 0.1.0: no way back of its own and no second copy of the configuration.
	repack "$PREV_DEB" $older 'rm -r DEBIAN/preinst usr/libexec usr/share/motif-node/motif-node.yaml && sed -i "/libexec\|share.motif-node.motif-node.yaml/d" DEBIAN/md5sums'
	key=$(sum "$KEY")
	pid=$(main_pid)

	# Before the new version is unpacked: dpkg goes back to the old one.
	if run_apt install $failing; then bad "the failing package installs"; fi
	same "package status after the failed upgrade" "$(installed_version)" "installed $PREV_VERSION"
	wait_for 20 replaced "$pid" || bad "$UNIT was not stopped and started again by the failed upgrade"
	same "running version after the failed upgrade" "$(running_binary_version)" "$PREV_VERSION"
	same "checksum of node.key after the failed upgrade" "$(sum "$KEY")" "$key"

	refute "the failed upgrade left a saved version" test -e $PREVIOUS

	# After it: the previous version comes back.
	goes_back $broken "the version before"
	apt install --reinstall $older
	refute "a version that starts left a saved version" test -e $PREVIOUS
	cp -p "$CONFIG" /tmp/config.saved
	printf '\nlog:\n  level: info\n' >>"$CONFIG"
	goes_back $broken "an older package with an edited configuration"
	cat /tmp/config.saved >"$CONFIG"

	# A package that cannot be unpacked leaves the way back of the broken version.
	systemctl mask --runtime motif-node-go-back.service >/dev/null 2>&1
	run_apt install $broken
	head -c 1000000 "$NEW_DEB" >/pkg/truncated.deb
	if dpkg --install /pkg/truncated.deb >/dev/null 2>&1; then bad "a truncated package installs"; fi
	expect "the saved version stays after a failed unpacking" grep -qx "Version: $PREV_VERSION" $PREVIOUS/package/DEBIAN/control
	run_apt install $broken
	systemctl unmask --runtime motif-node-go-back.service >/dev/null 2>&1
	expect "going back after a failed unpacking" /usr/libexec/motif-node/go-back
	expect "the previous version is back after a failed unpacking" went_back

	# By hand, when the device lost its power before the way back.
	systemctl mask --runtime motif-node-go-back.service >/dev/null 2>&1
	run_apt install $broken || bad "a version that does not start leaves dpkg with an error"
	systemctl unmask --runtime motif-node-go-back.service >/dev/null 2>&1
	expect "without the service the upgrade names the command" grep -q 'run: sudo /usr/libexec/motif-node/go-back' <<<"$APT_OUT"
	same "the version that does not start stays until then" "$(installed_version)" "installed 0.0.3"
	expect "going back by hand" /usr/libexec/motif-node/go-back
	expect "the previous version is back by hand" went_back
	apt install --reinstall "$PREV_DEB"
	wait_for 20 is_active "$UNIT" || bad "$UNIT is not active at the end"
	same "checksum of node.key at the end" "$(sum "$KEY")" "$key"
	end
}

check_upgrade() {
	begin "8 upgrade"
	local key config
	printf '\nlog:\n  level: debug\n' >>"$CONFIG"
	key=$(sum "$KEY")
	config=$(sum "$CONFIG")
	expect "an identity before the upgrade" test -n "$key"
	same "running version before the upgrade" "$(running_binary_version)" "$PREV_VERSION"

	apt install "$NEW_DEB"
	same "package status" "$(installed_version)" "installed $NEW_VERSION"
	wait_for 15 is_active "$UNIT" || bad "$UNIT is not active after the upgrade"
	same "running version after the upgrade" "$(running_binary_version)" "$NEW_VERSION"
	same "checksum of node.key" "$(sum "$KEY")" "$key"
	same "checksum of the edited configuration" "$(sum "$CONFIG")" "$config"
	expect "the new version's configuration lies next to the edited one" grep -qxF "$NEW_CONFIG_LINE" "$CONFIG.dpkg-dist"
	same "$UNIT enablement" "$(systemctl is-enabled "$UNIT" 2>&1)" enabled

	# Back, disable, and upgrade again.
	apt install --allow-downgrades "$PREV_DEB"
	systemctl disable --now "$UNIT" >/dev/null 2>&1
	apt install "$NEW_DEB"
	same "package status after the second upgrade" "$(installed_version)" "installed $NEW_VERSION"
	same "$UNIT enablement after an administrator's disable" "$(systemctl is-enabled "$UNIT" 2>&1)" disabled
	refute "the upgrade made the enable link again" test -e "$WANTS"
	refute "the upgrade started a disabled service" is_active "$UNIT"
	same "checksum of node.key after the second upgrade" "$(sum "$KEY")" "$key"
	systemctl enable --now "$UNIT" >/dev/null 2>&1
	wait_for 15 is_active "$UNIT" || bad "$UNIT is not active after enable"
	end
}

# distribution_units: the other services are as their packages ship them.
distribution_units() {
	local u
	for u in $DROPINS; do
		same "drop-ins of $u.service" "$(prop "$u.service" DropInPaths)" ""
		same "$u's command" "$(exec_start "$u")" \
			"$(sed -n 's/^ExecStart=//p' "$UNITS/$u.service")"
	done
	same "checksum of /etc/bluetooth/main.conf" "$(sum /etc/bluetooth/main.conf)" "$BLUEZ_CONF_SUM"
}

check_remove_and_purge() {
	begin "9 remove, purge, reinstall, restore"
	local key pid u left
	key=$(sum "$KEY")
	# The backup and the restore of docs/speaker.md.
	expect "the backup by hand" tar -czf /pkg/speaker.tar.gz -C / var/lib/motif-node etc/motif/motif-node.yaml
	pid=$(main_pid)
	expect "a running agent before the removal" test "$pid" != 0
	# The administrator's own masks, of our unit and of another.
	systemctl mask "$UNIT" bluealsa-aplay.service >/dev/null 2>&1
	# As many starts as systemd's limit allows in 10 s: the removal restarts it
	# all the same.
	systemctl reset-failed bluealsa.service
	for _ in 1 2 3 4 5; do
		systemctl restart bluealsa.service || bad "bluealsa.service does not restart before the removal"
	done

	apt remove motif-node
	expect "the removal says how to switch Bluetooth on" grep -q 'sudo rfkill unblock bluetooth' <<<"$APT_OUT"
	[ "$pid" = 0 ] || expect "the agent ended with the removal" gone "$pid"
	refute "the removal left /usr/bin/motif-node" test -e /usr/bin/motif-node
	expect "node.key survives the removal" test "$(sum "$KEY")" = "$key"
	expect "the configuration survives the removal" test -s "$CONFIG"
	for u in "$UNIT" bluealsa-aplay.service; do
		same "the administrator's mask of $u" "$(readlink "/etc/systemd/system/$u")" /dev/null
	done
	systemctl unmask bluealsa-aplay.service >/dev/null 2>&1
	distribution_units
	for u in snapclient bluealsa-aplay; do
		systemctl reset-failed "$u.service" 2>/dev/null
		systemctl start "$u.service" >/dev/null 2>&1
		same "$u.service condition after the removal" "$(prop "$u.service" ConditionResult)" yes
		is_active "$u.service" || bad "$u.service does not start after the removal"
	done

	apt purge motif-node
	same "$UNIT mask after the purge" "$(readlink "/etc/systemd/system/$UNIT")" /dev/null
	systemctl unmask "$UNIT" >/dev/null 2>&1
	systemctl daemon-reload
	# Everything that carries the name, the enable link and state of
	# deb-systemd-helper included. /pkg holds this test.
	left=$(find / -xdev \( -path /proc -o -path /sys -o -path /pkg \) -prune -o -name '*motif*' -print 2>/dev/null | tr '\n' ' ')
	same "files left after the purge" "$left" ""
	refute "/etc/motif is left after the purge" test -e /etc/motif
	same "package status after the purge" "$(installed_version)" ""
	distribution_units

	apt install "$NEW_DEB"
	same "package status after the reinstall" "$(installed_version)" "installed $NEW_VERSION"
	same "$UNIT enablement after the reinstall" "$(systemctl is-enabled "$UNIT" 2>&1)" enabled
	expect "the reinstall is enabled at boot" test -L "$WANTS"
	expect "a fresh configuration" test -s "$CONFIG"
	refute "the reinstall has an old identity" test -e "$KEY"
	refute "the agent runs without an identity" is_active "$UNIT"
	systemctl stop "$UNIT"
	expect "the restore by hand" tar -xzf /pkg/speaker.tar.gz -C /
	systemctl start "$UNIT"
	expect "the agent runs with the restored identity" is_active "$UNIT"
	same "checksum of the restored node.key" "$(sum "$KEY")" "$key"
	end
}

check_version_order() {
	begin "10 version order"
	local previous='' v
	for v in 0.0.0+dev.20261222140655.g1ab7571525c3 '0.1.0~rc.1' '0.1.0~rc.1+dev.20261223080000.g0123456789ab' \
		0.1.0 0.1.0+dev.20261223080000.g0123456789ab.dirty 0.1.0+dev.20261224080000.gfedcba987654 0.1.1; do
		[ -z "$previous" ] || expect "$previous < $v" dpkg --compare-versions "$previous" lt "$v"
		previous=$v
	done
	expect "$PREV_VERSION < $NEW_VERSION" dpkg --compare-versions "$PREV_VERSION" lt "$NEW_VERSION"
	end
}

# The second version ships another configuration file than the first.
NEW_CONFIG_LINE='# A line of the second version.'
begin "0 packages"
# repack expands the variable.
# shellcheck disable=SC2016
repack "$NEW_DEB" /pkg/new.deb 'echo "$NEW_CONFIG_LINE" >>etc/motif/motif-node.yaml'
NEW_DEB=/pkg/new.deb
end

# Lintian takes 20 s of one processor, so it runs beside the first steps.
timeout 180 runuser -u nobody -- env HOME=/tmp lintian --fail-on error "$ARM64_DEB" >/tmp/lintian.out 2>&1 &
LINTIAN=$!

# systemd-analyze (2) needs the installed programs.
check_fresh_install
check_unit_files
check_arm64_package
check_identity_and_sandbox
check_watchdog_and_crash
check_broken_config
check_failed_upgrade
check_upgrade
check_remove_and_purge
check_version_order

if [ ${#FAILED[@]} -gt 0 ]; then
	echo "FAILED: $(join "${FAILED[@]}")"
	exit 1
fi
echo "All steps passed."
