# Set up and look after a speaker

For the person who runs motif at home. A speaker is a Raspberry Pi with the motif speaker software, connected to an amplifier or an active speaker. The server comes first: [install.md](INSTALL.md).

## 1. Prepare the Raspberry Pi

- **Tested:** Raspberry Pi 4 Model B with 4 GB. Other 64-bit models may work.
- **System:** Raspberry Pi OS Lite (64-bit, Trixie). In Raspberry Pi Imager, set a host name, a user and your Wi-Fi, and switch on SSH.
- **Sound:** the headphone jack or a USB sound device.
- **Network:** the same home network as the server. A guest network does not work.
- **No Bluetooth keyboard or mouse:** it stops working on a speaker and loses its pairing. Use a USB one or SSH.

The server's own Raspberry Pi can be a speaker too. Do the steps below on it.

## 2. Get the speaker software

Download `motif-node_<version>_arm64.deb` from the [latest release](https://github.com/KoenigLukas/motif/releases/latest). Copy it to the speaker, for example:

```sh
scp motif-node_<version>_arm64.deb <user>@<speaker>:
```

To check the download first, get `SHA256SUMS` from the same release into the same folder and run `sha256sum --check --ignore-missing SHA256SUMS`: it must say OK.

To build the package yourself, run `./toolchain.sh go tool task package` in `node-agent/` on a machine with Docker.

## 3. Install and pair

On the speaker:

```sh
sudo apt install ./motif-node_<version>_arm64.deb
sudo motif-node-setup
```

The setup looks for the server and prints two keys and a pairing code. Keep it running.

1. In motif, open the administration, "New speakers". The speaker appears within a minute. Choose "Add".
2. Compare both keys with the ones the speaker printed. Go on only if they are the same.
3. Enter the pairing code and a name, and choose a room if you like.

The setup ends with "Adopted". The speaker now starts by itself whenever it has power.

A code is valid for 10 minutes; a new one follows by itself. If you closed the setup too early, run `sudo motif-node-setup -force`, add the newest entry in motif and reject the older one.

## 4. Choose the sound output

Open the speaker in motif and set "Output" to the headphone jack or your USB device. "Volume at the start" is the volume with which a playback begins. "Check the connection" tests the way from the server to the speaker.

## Change its settings

Name, room, output and volume are set in motif. What is left is in `/etc/motif/motif-node.yaml` on the speaker, and most homes never need it. The file shows every setting with its default. Remove the `#` before a setting and before the line of its section, change it, and restart the speaker software:

```sh
sudo systemctl restart motif-node
```

| Setting | For |
|---|---|
| `log`, `level` | `debug` writes more messages while you look for a problem |
| `node_api`, `port` | Another port when 18000 is taken. Change it before you pair the speaker |
| `node_api`, `bind` | The one address of the speaker on which the server may reach it |

With a mistake in the file the speaker software does not start; the messages name the line or the setting.

## Update

Update the server first. Then install the newer package on each speaker, the same way as the first one:

```sh
sudo apt install ./motif-node_<new version>_arm64.deb
```

The music on this speaker stops for a moment. Pairing and settings stay.

If the new version does not start, the version from before comes back by itself in about a minute, with its pairing and settings. The installation says so. To see what happened:

```sh
sudo journalctl -u motif-node-go-back -u motif-node -n 50
```

If the power failed during the update, run `sudo dpkg --configure -a` and install the new package again. If it does not start, the old version comes back as described.

A version that starts is kept. To return to an older one all the same, install its package with `sudo apt install --allow-downgrades ./motif-node_<old version>_arm64.deb`.

If apt asks about `/etc/motif/motif-node.yaml`, keep your version (the default).

## Back up and restore

motif's backup on the server holds the speaker's name, room and permissions. The speaker itself holds only its key and its pairing. You can save them for the day its SD card dies:

```sh
sudo tar -czf motif-speaker.tar.gz -C / var/lib/motif-node etc/motif/motif-node.yaml
```

**The file holds the speaker's key.** Copy it to another machine and keep it where nobody else can read it.

**A new SD card, with that file:** prepare the card as in step 1 and install the package, but skip `motif-node-setup`. Then:

```sh
sudo systemctl stop motif-node
sudo tar -xzf motif-speaker.tar.gz -C /
sudo systemctl start motif-node
```

The speaker is back in motif with its name and its room. Never run two devices with the same file.

**A new SD card, without it:** pair the speaker as in step 3, as a new one. In motif, remove the old one ("Remove speaker"), then give the new one its name, room, output and permissions.

**A new server:** when you restore the server's backup on it, the speakers find it by themselves. Without a backup, pair each speaker again with `sudo motif-node-setup -force`.

## Remove

Remove the speaker in motif first. Then, on the speaker:

```sh
sudo apt purge motif-node
```

This also deletes its pairing and settings; `sudo apt remove motif-node` keeps them. Bluetooth stays switched off on the device. To switch it on: `sudo rfkill unblock bluetooth`.

## When something is wrong

`systemctl status motif-node` shows whether the speaker software runs, and `sudo journalctl -u motif-node -n 50` shows its last messages. motif shows the same messages under the speaker's "Log".

| What you see | What to do |
|---|---|
| The setup finds no server | Both must be in the same network. Some mesh systems block the search; give the address by hand: `sudo motif-node-setup -server https://<the server's IP address>:9443` |
| The setup finds several servers | Name yours with `-server`, as above |
| The keys differ | Do not add the speaker. Another device answers in place of yours, or you compare with an older attempt: reject it and run `sudo motif-node-setup -force` |
| The pairing code is refused | It is older than 10 minutes. Use the newest one the setup printed |
| The speaker is offline | Check power and Wi-Fi. After a restart it needs about a minute. If the server has a new address, the speaker finds it by itself within about two minutes |
| It stays offline and its messages say that it needs a fresh setup | The server does not know it any more. Run `sudo motif-node-setup -force` and add it again |
| It plays, but there is no sound | Check "Output" in motif, the cable and the amplifier. Use "Check the connection". If the server's address changed, see the table in [install.md](INSTALL.md#when-something-is-wrong) |
| It is very quiet at full volume | Raise the device's own level: `alsamixer` on the speaker, F6 for the sound card, then `sudo alsactl store` |
| A phone does not find the speaker | Bluetooth is on only while motif waits for a phone. Start the Bluetooth playback in motif first |
