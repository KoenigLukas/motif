# motif for Home Assistant

**Experimental.** This integration shows each motif room as a media player in Home Assistant. It has been tested with simulated speakers only.

## What it does

- **Rooms as players:** title, artist, cover and position; play, pause, next, previous, seek, stop, shuffle, repeat.
- **Volume per room**, also while rooms play together.
- **Libraries** in the media browser, with covers: play a song and what follows on its album, a folder or a library, or put songs and folders in the queue.
- **Finds motif by itself** when both are on the same network.
- **Rooms together:** join rooms and take them out again.
- **Live:** changes made in motif show within a second.

## What it does not do

- **Announcements** and music from other addresses: motif plays only its own libraries.
- **Start Bluetooth:** a phone that plays in motif shows up, but is started in motif.

New music replaces what the room plays before it starts. When it cannot start, the room is silent.

## Install

1. Copy the folder `custom_components/motif` into the folder `custom_components` of your Home Assistant configuration and restart Home Assistant.
2. Under Settings, "Devices & services", Home Assistant shows the motif it found; choose "Add". When it finds none, choose "Add integration" and "motif" and enter the address you open motif with in the browser.
3. Sign in with your motif user. Home Assistant can then control the rooms that this user can. To give it fewer rooms, create a user of its own in motif.
4. Home Assistant shows a fingerprint. Compare it with the one your server printed ([installation guide](../INSTALL.md#3-open-motif)), then confirm.

**Your password is not kept.** Home Assistant swaps it for an access of its own, which opens rooms, playback and libraries only. That access is stored unencrypted in Home Assistant and in its backups, as with every integration. To take it back, remove "Home Assistant" under "Connected programs" in your motif profile. A new motif password does not end it.

When the access was removed or the confirmed certificate changes, Home Assistant asks for the sign-in again.

Finding motif does not work across guest networks, or when Home Assistant runs in a container without the host network. Enter the address then.

## Update

Replace the folder `custom_components/motif` with the new one and restart Home Assistant. You stay signed in.

## Develop

`./check.sh` checks the code and runs the tests in Docker, against the Home Assistant release that `Dockerfile.dev` names. Other releases are not tested.
