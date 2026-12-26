# motif for Home Assistant

**Experimental.** This integration shows each motif room as a media player in Home Assistant. It has been tested with simulated speakers only.

## What it does

- **Rooms as players:** title, artist, cover and position; play, pause, next, previous, seek, stop, shuffle, repeat.
- **Volume per room**, also while rooms play together.
- **Libraries** in the media browser: play a song, a folder or a library, or add songs and folders to the queue.
- **Rooms together:** join rooms and take them out again.
- **Live:** changes made in motif show within a second.

## What it does not do

- **Announcements** and music from other addresses: motif plays only its own libraries.
- **Start Bluetooth:** a phone that plays in motif shows up, but is started in motif.
- **Find motif by itself:** you type in the address.

New music replaces what the room plays before it starts. When it cannot start, the room is silent.

## Install

1. In motif, create a user for Home Assistant, **without administrator rights** and with access to the rooms it should control.
2. Copy the folder `custom_components/motif` into the folder `custom_components` of your Home Assistant configuration and restart Home Assistant.
3. Under Settings, "Devices & services", choose "Add integration" and "motif". Enter the address you open motif with in the browser, and the user of step 1.
4. Home Assistant shows a fingerprint. Compare it with the one your server printed ([installation guide](../INSTALL.md#3-open-motif)), then confirm.

**The password is stored unencrypted** in Home Assistant and in its backups, as with every integration. So use a user of its own, not yours.

When the password or the confirmed certificate changes, Home Assistant asks for the sign-in again.

## Develop

`./check.sh` checks the code and runs the tests in Docker, against the Home Assistant release that `Dockerfile.dev` names. Other releases are not tested.
