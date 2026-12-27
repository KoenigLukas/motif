# The machine of the install test (run.sh): a base Debian with git and sudo, and
# Docker Engine as its own daemon. Test infrastructure, never shipped. The second
# device of the test uses the same image without the daemon.
#
# The Docker programs are static, so they run on Debian too; it stands for the
# system of the Pi (the image docker:dind itself is Alpine with BusyBox tools).
FROM docker:29.10.1-dind@sha256:637dfe00c0d4978768f4037864ecf8cb35f7a7ca6125f588fda21846f324141f AS engine

FROM debian:13-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0

# install.sh needs git, iproute2 and util-linux; the daemon iptables and kmod;
# the test curl, jq and openssl. sudo skips the account check: the AppArmor profile
# unix-chkpwd of an Ubuntu host blocks its helper in a privileged container (TI-071).
RUN apt-get update \
    && apt-get install -y --no-install-recommends \
        ca-certificates curl git iproute2 iptables jq kmod openssl procps sudo util-linux \
    && rm -rf /var/lib/apt/lists/* \
    && useradd --create-home --shell /bin/bash pi \
    && echo 'pi ALL=(ALL) NOPASSWD: ALL' >/etc/sudoers.d/pi \
    && sed -i 's/^@include common-account$/account required pam_permit.so/' /etc/pam.d/sudo \
    && grep -q '^account required pam_permit.so$' /etc/pam.d/sudo

COPY --from=engine /usr/local/bin/ /usr/local/bin/
COPY --from=engine /usr/local/libexec/docker/ /usr/local/libexec/docker/
COPY --chmod=0755 machine.sh /usr/local/sbin/motif-test-machine

CMD ["motif-test-machine"]
