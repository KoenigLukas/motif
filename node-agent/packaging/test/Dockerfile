# Debian 13 with systemd as PID 1 for the node package's lifecycle test
# (ADR 0121). Built and started by run.sh only.
#
# No emulation: run.sh passes the engine's own platform.
FROM debian:13-slim@sha256:faa19aad47c2bab02ff384beff2e98af8a452d6a089015a639b502e123d48979

# The package's dependencies are installed here, so the test container needs
# no network. /etc/dpkg/dpkg.cfg.d/docker drops documentation and
# /usr/sbin/policy-rc.d forbids service starts: a real device has neither.
# force-unsafe-io: dpkg waits for the disk after every file, which tests nothing here and holds up
# whatever else runs on the host.
RUN rm -f /etc/dpkg/dpkg.cfg.d/docker \
	&& apt-get update \
	&& DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
		systemd systemd-sysv dbus init-system-helpers \
		bluez bluez-alsa-utils snapclient \
		lintian openssl \
	&& rm -rf /var/lib/apt/lists/* \
	&& rm -f /usr/sbin/policy-rc.d \
	&& echo force-unsafe-io >/etc/dpkg/dpkg.cfg.d/unsafe-io

# There is no Bluetooth controller, so bluetoothd never runs, and with BlueZ's
# D-Bus activation file every call to it waits (25 s for each restart of BlueALSA).
# Only the step that measures the agent's own start puts the file back.
RUN mkdir /opt/bluez-activation \
	&& mv /usr/share/dbus-1/system-services/org.bluez.service /opt/bluez-activation/

# The container is privileged, so these units would act on the host's kernel:
# device events, modules, sysctl values, binfmt handlers and the clock.
RUN systemctl mask \
	systemd-udevd.service systemd-udevd-control.socket systemd-udevd-kernel.socket \
	systemd-udev-trigger.service systemd-udev-settle.service \
	systemd-modules-load.service systemd-sysctl.service systemd-binfmt.service \
	proc-sys-fs-binfmt_misc.automount systemd-timesyncd.service \
	systemd-pstore.service systemd-random-seed.service systemd-remount-fs.service \
	systemd-hwdb-update.service systemd-firstboot.service \
	dev-hugepages.mount dev-mqueue.mount \
	sys-kernel-config.mount sys-kernel-debug.mount sys-kernel-tracing.mount sys-fs-fuse-connections.mount \
	getty.target console-getty.service

ENV container=docker
STOPSIGNAL SIGRTMIN+3
CMD ["/sbin/init"]
