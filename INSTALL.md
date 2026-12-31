# Install the motif server

For the person who runs motif at home. One script installs the server on a Linux machine with Docker; a Raspberry Pi 4 that is also a speaker is fine.

## 1. Prepare the machine

- A 64-bit Linux: Raspberry Pi OS Lite (64-bit), Debian or Ubuntu.
- A **fixed address**: give the machine a fixed IP address in your router. Speakers remember this address.
- **Docker Engine**, by the official steps for your system: <https://docs.docker.com/engine/install/>. Docker Desktop does not work.
- **git:** `sudo apt install git`
- **Your music**, if it is on this machine or a NAS: a folder that everybody on the machine may read. Mount a NAS share first, so that it is mounted again after a restart (`/etc/fstab`).

## 2. Install

```sh
git clone https://github.com/KoenigLukas/motif.git
cd motif
sudo server/install.sh --music /path/to/your/music
```

Leave `--music` out if you want to upload music in the browser only. `sudo server/install.sh --help` lists the other options.

Don't interrupt the first run. If the power fails or your SSH connection drops during it, run the script again before you use motif: it goes on or says what to do.

The script checks the machine first. If something is missing, it says what and changes nothing. Then it gets motif, creates the keys and passwords, and starts it. For a published version it downloads the finished images, which takes some minutes and needs 3 GB of free disk. Your own changes to the code are built on the machine: more than half an hour on a Raspberry Pi, with 8 GB of free disk and 2 GB of free memory. To build a published version yourself, add `--build`.

At the end it prints the web address, the setup page for your devices, the certificate's fingerprint and one command. **Run that command** to create your administrator:

```sh
sudo docker compose -p motif exec server /motif-server setup-admin
```

## 3. Open motif

1. On each phone and computer, once: open the printed setup page, `http://<address>/trust`, and follow the steps for your device. Afterwards its browser no longer warns about motif. It takes a few minutes and works without internet.
2. During these steps the device shows the certificate's fingerprint. Go on only if it is the printed one. To print it again: `sudo docker compose -p motif exec server /motif-server fingerprint`, line "home certificate authority".
3. Open the web address and sign in with your administrator.

You can skip the setup page: the browser then warns, and again about once a year, when the certificate is renewed. The certificate counts only for home addresses (a private IP address, or a name such as `motif.local` or `music.home.arpa`). At any other name the warning stays. If you want no setup on any device, see [A certificate without setup](#a-certificate-without-setup).

Always use the printed address. With another one, `https://motif.local` included, the page may open, but signing in fails. To use that name instead, run the script again with `--address motif.local`; not every phone finds such names.

## 4. Add your music

The script prints what to enter under "Your music". Create a library in the administration, under libraries, with exactly these values:

- **Type:** "Folder on the server", or "NAS share mounted on the server" for a NAS.
- **Path:** your folder as the server sees it, for example `/srv/motif-music` or `/srv/motif-music/usb/Music`.
- **Expected mount source:** only for a NAS, and only when the script prints one.

A library without a path is stored by motif itself, and you upload to it in the browser.

**Music on a USB disk or NAS:**

- Mount it below `/mnt`, for example at `/mnt/usb`, and name a folder on it: `--music /mnt/usb/Music`. If the disk is missing at the start, the server runs without it and finds the music once the disk is there.
- Mount it read-only (option `ro` in `/etc/fstab`), so that nothing can change your files.
- Other disks below `/mnt` are visible to the server too, as far as everybody may read them.

## 5. Add speakers

A speaker is a Raspberry Pi with Raspberry Pi OS Lite (64-bit, Trixie); the server's own Pi can be one too. Download `motif-node_<version>_arm64.deb` from the [latest release](https://github.com/KoenigLukas/motif/releases/latest). Copy it to the speaker and run there:

```sh
sudo apt install ./motif-node_<version>_arm64.deb
sudo motif-node-setup
```

The speaker looks for the server and appears in the administration, where you accept it with the code it prints. Keep the command running until then.

[The speaker guide](SPEAKER.md) has every step, settings, updates, backups and help when something goes wrong.

## A certificate without setup

With a public name, every phone and computer opens motif without a warning and without step 3, guests included. It is an option; without it everything stays as described above.

**What you should know first:**

- The name is public, for good. Everybody can look up that it has a certificate and which home address it leads to, such as `192.168.1.20`. That address works only in your home. Nothing of motif opens to the internet, and you forward no port.
- The server needs internet every few weeks to renew the certificate. It does that by itself.
- Without internet, or when DuckDNS is down, the name may not open. The address from step 2 always works, with the setup page as before.
- The certificate comes from [Let's Encrypt](https://letsencrypt.org/repository/), whose terms you accept with this option.

**Set it up:**

1. Sign in at [duckdns.org](https://www.duckdns.org) and add a free name, for example `my-motif`. The token stands at the top of that page. Treat it like a password.
2. Run the script with the name. It asks for the token and waits for the certificate, which takes a minute or two:

   ```sh
   sudo server/install.sh --duckdns my-motif
   ```

3. Open `https://my-motif.duckdns.org` and sign in. The two addresses have separate sign-ins.

**If the name does not open**, your router probably hides names that lead into the home (DNS rebind protection). Enter the name there as an exception. In a FRITZ!Box: Home Network, Network, Network Settings, DNS Rebind Protection.

**With a domain of your own**, do step 1 as well, then set two records at your domain's provider:

| Name | Type | Value |
|---|---|---|
| `music.example.org` | A | the server's address in your home, for example `192.168.1.20` |
| `_acme-challenge.music.example.org` | CNAME | `my-motif.duckdns.org` |

Then run `sudo server/install.sh --duckdns my-motif --own-domain music.example.org`. DuckDNS is used only to prove that the domain is yours, so motif never gets a key to your domain.

To see until when the certificate is valid, or why it is missing:

```sh
sudo docker compose -p motif exec server /motif-server public-certificate
```

To stop using the name: `sudo server/install.sh --no-duckdns`, then delete it at duckdns.org. After restoring a backup on a new machine, run the script with `--duckdns` once more.

## Install with an AI agent

If you use a coding agent that can run commands on your machine, or reach it over SSH, give it this text. It uses the same steps as above, so you can take over at any point.

```text
Install motif on this machine by following INSTALL.md in
https://github.com/KoenigLukas/motif. Read it completely first.

- Ask me for: my music folder, whether this machine is also a speaker, and
  whether its IP address is fixed in the router.
- Show me what you will install before you change anything.
- Run server/install.sh as the guide says. If it lists problems, explain them
  and ask before you fix them. Do not edit the script or skip its checks.
- Leave to me: creating the administrator (setup-admin), so that you never see
  the password, setting up my phones and computers on the printed setup page
  and comparing the fingerprint there, and accepting the speaker with its code.
- Do not open or forward ports, and do not delete data or Docker volumes.
- At the end, check with "sudo docker compose -p motif ps" that every service
  is healthy (announcer has no health check and only shows "Up"),
  and tell me the web address, the setup page and the fingerprint.
```

## Update

```sh
cd motif
git pull
sudo server/install.sh
```

Keys, accounts, music and settings stay. `--address`, `--music`, `--sound-buffer`, `--duckdns`, `--spotify` and `--no-monitoring` are remembered.

Afterwards:

- A browser tab that is still open keeps the old pages. It says that motif was updated and offers to reload. A tab from version 0.2.0 or older doesn't: reload it yourself.
- Update each speaker, the server's own Pi included if it is one: [install the new speaker package](SPEAKER.md#update).

The script asks first. Then it saves accounts, speakers, settings and keys in `/var/backups/motif` and keeps the three newest of these files. Sometimes a new version also brings a new PostgreSQL, the database program. The script says so before it asks. motif is then off for some minutes while the data moves, and the disk needs room for a second copy of it. If the new version does not start, the script brings the previous one back with the saved data and says so. The messages of the failed version are in `/var/backups/motif/last-rollback.log`.

## Spotify (experiment)

You can choose a speaker or a room in the Spotify app, like any other device in your home. This is an experiment and off unless you turn it on. It uses Spotify's own program Soloist, which motif may not ship: your server downloads it from Spotify.

You need:

- **Your own Soloist key.** You create it with a Spotify account that has Premium. Never share it and never use somebody else's. The page in motif links to the place where you get it.
- **Internet** for Spotify itself, for the first download, and to renew Spotify's program, which stops working after 90 days. motif renews it by itself.

1. Run `sudo server/install.sh --spotify`. Later updates keep it on.
2. In motif, open the administration and then **Spotify (experimental)**. Enter the key, accept Spotify's terms and wait until the status is **Ready**.
3. Turn on the speakers and rooms that shall appear in Spotify.

Everyone in your home network then sees them in the Spotify app and can play there with their own account, also people without an account in motif. A speaker that already plays something else is hidden until it is free.

**Good to know:**

- Spotify's terms allow personal use at home only, not in a business or in public. Spotify can change or end this at any time.
- Spotify's program can send crash reports to Spotify. They may contain your key or what was played. motif cannot switch that off.
- Spotify's program finds phones through your server's own network. If a firewall runs on the server, allow your home network, for example with `sudo ufw allow from 192.168.0.0/24`. The program chooses new ports at each start.
- The key and the sign-ins are in no backup of motif. After a restore on a new machine, enter the key again.

To turn it off: `sudo server/install.sh --no-spotify`. The script asks whether to delete the key and the sign-ins too.

## Charts and logs

The administration has a page **System**. It shows how the server and the speakers are doing, with charts of the last 30 days, and the logs of all parts of the last 14 days. Everything stays on your machine.

This is on by default and needs about 100 MB of memory and up to about 1 GB of disk. To save that, turn it off:

```sh
sudo server/install.sh --no-monitoring
```

This also deletes the charts and logs collected so far. The page then shows only the present state. `--monitoring` turns them on again.

## Back up and restore

An update saves the data by itself, but on the same disk. For the day that disk dies, make a backup on another one now and then, for example a USB disk or a NAS:

```sh
sudo server/backup.sh create --to /mnt/usb
```

It prints the new file's path. motif keeps playing. Music uploaded in the browser is included only with `--with-music`; the file is then as large as all of it, so the disk needs that much space. Your own music folder is never included.

**The file holds passwords and keys.** Keep it where nobody else can read it.

To go back to a backup:

```sh
sudo server/backup.sh list
sudo server/backup.sh restore /var/backups/motif/<file>
```

It asks first, saves the present data and then replaces it. No music file is deleted.

**On a new machine or SD card:** install motif as in steps 1 and 2, with the same address and music folder as before, then restore the backup. You need no new administrator. Speakers and browsers know the server again, because its keys are in the backup.

A backup from a newer version is refused: update motif first.

## Stop, start, remove

```sh
sudo docker compose -p motif stop
sudo docker compose -p motif start
```

motif starts with the machine unless you stopped it.

To remove it and keep the data: `sudo docker compose -p motif down`. To erase everything, accounts and uploaded music included, use `down --volumes` and delete `/etc/motif/compose`, `/etc/motif/secrets`, `/etc/motif/env` and `/etc/motif/release`. Leave other files in `/etc/motif` alone: they belong to the speaker software.

## When something is wrong

| What you see | What to do |
|---|---|
| The script stops before it installs | It lists what is missing. Fix that and run it again |
| Downloading an image fails | Run the script again; it goes on where it stopped. With `--build` it builds the images itself |
| An update ends with "Going back failed too" | Read the last lines it printed, fix the cause (often a full disk) and run the script again. The data is in the named file |
| The data cannot be saved before an update | The script says why and changes nothing. If the database is broken for good, `--no-backup` updates without a way back |
| The browser still warns after the setup | Restart the browser. On an iPhone, check the last step: the switch under Certificate Trust Settings. The address must be the printed one |
| motif does not start after a power cut during an update | Run the script again: it repairs what was cut off |
| The page does not open | `sudo docker compose -p motif ps` should show every service as running. Otherwise: `sudo docker compose -p motif logs --tail 50` |
| Signing in is refused at once | Use exactly the printed web address |
| The browser warns at the name from DuckDNS | The renewal failed for weeks. `sudo docker compose -p motif exec server /motif-server public-certificate` says why. Until it is solved, use the address from step 2 |
| A speaker does not find the server | Both must be in the same network; guest networks and some mesh systems block the search. Give the speaker the address by hand (step 5) |
| Play and Next take a second to be heard | The speakers hold the sound for one second, so that weak Wi-Fi makes no gaps. With good Wi-Fi, run the script with `--sound-buffer 400`. If there are gaps, take a larger number, or 1000 again |
| A speaker shows as playing but is silent | The machine's address changed. Give it its old address back in the router |
| A speaker does not appear in the Spotify app | The phone must be in the same network, not a guest network. Is the speaker turned on under Spotify in the administration, online and not playing? If a firewall runs on the server, see "Spotify" |
| The music library is unavailable or empty | Is the disk or share mounted? May everybody read it? If the script warned about your folder, also run `sudo docker compose -p motif restart server` |
| The machine has a new address for good | Run the script again; it names the command if the old address was set with `--address`. Speakers find the server again by themselves within about two minutes. One that does not (another network, no DNS-SD) must be set up again: `sudo motif-node-setup -force -server https://<the server's IP address>:9443` |

**Network.** motif needs TCP 80, 443, 9443 and 1704 and UDP 5353 from your own network. The script changes no firewall, and a `ufw` rule does not close ports that Docker opened. **Never forward these ports in your router**: motif is made for the home network only.
