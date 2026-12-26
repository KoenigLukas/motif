#!/bin/sh
# The start of the test machine: nothing but Docker, as on a Pi where it is
# enabled at boot. /run is a tmpfs, so a restart begins like a real one.
set -eu
# The router's address is this host, where the Go tests of other sessions may
# announce servers of their own on every network. They are not in this LAN.
iptables --insert INPUT --source "$TEST_ROUTER" --protocol udp --dport 5353 --jump DROP
exec dind dockerd --host=unix:///var/run/docker.sock
