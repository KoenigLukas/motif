# motif

**Music in every room.** motif plays your own music on speakers all over your home. You run it yourself: one server in your network, one Raspberry Pi per speaker, and a web page to control it all. No cloud and no subscription.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="images/rooms-desktop-dark.webp">
  <img src="images/rooms-desktop-light.webp" alt="Home on a computer: Living room, Kitchen and Studio play, each in the colours of its cover, Bedroom is ready, and the player bar runs along the bottom.">
</picture>

<table>
  <tr>
    <td width="76%"><picture><source media="(prefers-color-scheme: dark)" srcset="images/player-desktop-dark.webp"><img src="images/player-desktop-light.webp" alt="The player of the kitchen on a computer: the cover, the playback controls, the volume, the speakers and the queue."></picture></td>
    <td width="24%"><picture><source media="(prefers-color-scheme: dark)" srcset="images/rooms-phone-dark.webp"><img src="images/rooms-phone-light.webp" alt="Home on a phone, with the player bar and the navigation at the bottom."></picture></td>
  </tr>
</table>

## What it does

| | |
|---|---|
| **Play to** | One speaker, a room or a group of rooms, with a volume for each speaker |
| **Play from** | A folder on the server, a NAS, files uploaded in the browser, or a phone over Bluetooth |
| **Find music** | By album, artist, song, genre or folder, with one search, favourites and playlists that can fill themselves |
| **Control** | Queue, shuffle, repeat, seek, covers, lyrics and a sleep timer; rooms can join and leave while music plays |
| **See your home** | A 3D view of every floor shows what plays where; carry a cover to another room to play it there |
| **Share** | Accounts and groups, with rights for each speaker, room and group |
| **Keep an eye on it** | Charts and logs of the server and every speaker on one page, kept at your home |
| **Use it on** | Phone and computer, light and dark, in English and German |

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="images/house-desktop-dark.webp">
  <img src="images/house-desktop-light.webp" alt="The house in 3D: the ground floor with the living room and the kitchen, each with its speakers and the cover of what plays there, and the walls of the upper floor above it.">
</picture>

### With Home Assistant

Each room becomes a media player, so your dashboards and automations can use it. Your music is in Home Assistant's media browser, with covers and a search, and a card shows your house as a floor plan with what plays in each room. This is experimental: [what it does and how to set it up](home-assistant/README.md).

<table>
  <tr>
    <td width="55%"><picture><source media="(prefers-color-scheme: dark)" srcset="images/home-assistant-players-dark.webp"><img src="images/home-assistant-players-light.webp" alt="A Home Assistant dashboard: the floor plan with the covers of what plays in the living room and the kitchen, and the players of both rooms."></picture></td>
    <td width="45%"><picture><source media="(prefers-color-scheme: dark)" srcset="images/home-assistant-browser-dark.webp"><img src="images/home-assistant-browser-light.webp" alt="The music library in Home Assistant's media browser: albums with their covers, and the player of the living room."></picture></td>
  </tr>
</table>

## What you need

- **A server:** 64-bit Linux with Docker Engine, on Arm or x86.
- **A speaker:** a Raspberry Pi with Raspberry Pi OS Lite (64-bit, Trixie), connected to an amplifier or active speaker by its headphone jack or a USB sound device.

One Raspberry Pi can be both. Tested is the Raspberry Pi 4 Model B with 4 GB; other 64-bit models may work.

## Install

```sh
git clone https://github.com/KoenigLukas/motif.git
cd motif
sudo server/install.sh --music /path/to/your/music
```

The script checks your machine before it changes anything, downloads motif and starts it. At the end it tells you how to create your account and how to set up your phones and computers. Then add a speaker. **[The installation guide](INSTALL.md)** has every step, updates, backups and help when something goes wrong; [the speaker guide](SPEAKER.md) has the same for a speaker.

**Updates are safe to try:** the script saves accounts, speakers and settings first and brings the old version back if the new one does not start. A speaker does the same.

**With an AI agent:** if you use a coding agent that can reach your machine, give it [the text in the guide](INSTALL.md#install-with-an-ai-agent).

## Good to know

This is an early version (0.x), made for one home and shared as it is.

- **Home network only.** Never forward motif's ports in your router.
- **The music stream is not encrypted.** Others in your network could listen in or disturb it. Sign-in and control are encrypted.
- **Each phone and computer needs a short setup.** Your server makes its own certificate, so browsers warn about it until the device trusts it. motif's setup page shows the steps; they take a few minutes, once per device. With a free name from DuckDNS or your own domain, [no device needs this setup](INSTALL.md#a-certificate-without-setup).
- **Several speakers at once:** tight sync between two Raspberry Pis has not been measured yet.
- **Home Assistant is experimental.** It has been tested with simulated speakers only.
- **Bluetooth keyboards and mice** stop working on a speaker. Use USB ones.
- **Spotify is an experiment** and off unless you turn it on. You need your own key from Spotify, which takes a Premium account; [the guide](INSTALL.md#spotify-experiment) has the steps.
- **No AirPlay.**

## Problems and security

Report bugs under [Issues](https://github.com/KoenigLukas/motif/issues), with the version and what you see. Report security problems [privately](https://github.com/KoenigLukas/motif/security/advisories/new), not as an issue.

## How it works

```mermaid
flowchart LR
    browser["Browser"] -- "HTTPS" --> server
    music[("Music folder<br/>or NAS")] --> server
    subgraph host["Server, in Docker"]
        server["motif server"] --> audio["FFmpeg and Snapcast"]
        server --> db[("PostgreSQL")]
    end
    subgraph pi["Raspberry Pi"]
        agent["Speaker software"] --> out["Sound output"]
    end
    server <-- "encrypted control" --> agent
    audio -- "music" --> agent
    phone["Phone"] -- "Bluetooth" --> agent
```

| Folder | What is in it |
|---|---|
| `server/` | The server in Go, its containers and the installer |
| `web/` | The web interface in React and TypeScript |
| `node-agent/` | The speaker software in Go and its Debian package |
| `home-assistant/` | The integration for Home Assistant |
| `contracts/` | The API descriptions both sides are generated from |

Codes in comments such as `ADR 0122` or `FR-OPS-005` refer to design notes that are not published.

All tools run in Docker. In `server/` and `node-agent/`, `./toolchain.sh go tool task --list` shows the commands; in `web/`, `docker compose -f compose.dev.yaml up dev` starts the interface with made-up data.

## Licence

[Apache License 2.0](LICENSE). Parts by others keep their own licences: [third-party notices](THIRD_PARTY_NOTICES.md).
