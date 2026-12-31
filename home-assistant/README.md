# motif for Home Assistant

**Experimental.** This integration shows each motif room as a media player in Home Assistant. It has been tested with simulated speakers only.

## What it does

- **Rooms as players:** title, artist, cover and position; play, pause, next, previous, seek, stop, shuffle, repeat.
- **Volume per room**, also while rooms play together.
- **Music** in the media browser, with covers: playlists, favourites, artists, albums, genres and the folders of your libraries. Play any of them or put them in the queue.
- **Search** over songs, albums, artists and playlists.
- **Floor plan:** a dashboard card with one floor at a time and what plays in each room.
- **Sleep timer:** set and clear it from an automation, and see when the music ends.
- **Speakers:** each room says when one of its speakers is offline.
- **Finds motif by itself** when both are on the same network.
- **Rooms together:** join rooms and take them out again.
- **Live:** changes made in motif show within a second.

## What it does not do

- **Announcements** and music from other addresses: motif plays only its own libraries.
- **Start Bluetooth or Spotify:** what plays from there shows up with its song, but is started on the phone or in motif.

New music replaces what the room plays before it starts. When it cannot start, the room is silent.

The playlists and favourites are those of the motif user that Home Assistant is signed in with. Everybody who uses this Home Assistant sees them.

## The floor plan

Edit a dashboard, choose "Add card" and "motif house". Right after the installation, reload the page in the browser first. The rooms stand where you placed them in the house in motif; rooms without a place stand below them. A tap on a room opens its player.

## Install

1. Copy the folder `custom_components/motif` into the folder `custom_components` of your Home Assistant configuration and restart Home Assistant.
2. Under Settings, "Devices & services", Home Assistant shows the motif it found; choose "Add". When it finds none, choose "Add integration" and "motif" and enter the address you open motif with in the browser.
3. Sign in with your motif user. Home Assistant can then control the rooms that this user can. To give it fewer rooms, create a user of its own in motif.
4. Home Assistant shows a fingerprint. Compare it with the one your server printed ([installation guide](../INSTALL.md#3-open-motif)), then confirm.

**Your password is not kept.** Home Assistant swaps it for an access of its own, which controls the music and reads rooms, floors and libraries, nothing else. That access is stored unencrypted in Home Assistant and in its backups, as with every integration. To take it back, remove "Home Assistant" under "Connected programs" in your motif profile. A new motif password does not end it.

When the access was removed or the confirmed certificate changes, Home Assistant asks for the sign-in again.

Finding motif does not work across guest networks, or when Home Assistant runs in a container without the host network. Enter the address then.

## Update

Replace the folder `custom_components/motif` with the new one and restart Home Assistant. You stay signed in. Update motif first: the music, the search and the floor plan need motif 0.4.0.

## Develop

`./check.sh` checks the code and runs the tests in Docker, against the Home Assistant release that `Dockerfile.dev` names. Other releases are not tested.
