# Third-party notices

motif is licensed under the [Apache License 2.0](LICENSE). The parts below belong to others and keep their own licences.

## In this repository

| Part | Where | Licence |
|---|---|---|
| Instrument Sans, by The Instrument Sans Project Authors | `web/src/styles/fonts/` | [SIL Open Font License 1.1](web/src/styles/fonts/OFL-instrument-sans.txt) |
| Spotify's logo and icon, trademarks of Spotify AB | `web/src/components/spotify/` | Not under an open licence; used only to mark what comes from Spotify, after [Spotify's guidelines](https://developer.spotify.com/documentation/design) |
| Lucide icons, partly from Feather by Cole Bemis | `web/src/icons/` | [ISC and MIT](web/src/icons/LICENSE) |

## Programs motif runs

They are separate programs; this repository does not contain them. Snapcast's server and FFmpeg are in motif's audio image, PipeWire and WirePlumber in its Spotify image, as unchanged Debian packages. **Their source code,** and that of every other Debian package in the two images, is attached to each [release](https://github.com/KoenigLukas/motif/releases). The rest comes from Debian, Raspberry Pi OS or Docker Hub when you install.

| Program | Used for | Licence |
|---|---|---|
| Snapcast 0.31 | Sending the music to the speakers | GPL-3.0-or-later |
| FFmpeg 7.1, as Debian builds it | Reading music files | GPL-2.0-or-later |
| PipeWire 1.4 and WirePlumber 0.5 | Sound of the Spotify experiment | MIT, parts of PipeWire LGPL-2.1-or-later |
| Spotify Soloist | The Spotify experiment. In no part of motif: a server where it is turned on downloads it from Spotify | Closed; [Spotify's terms](https://developer.spotify.com/terms) |
| PostgreSQL | Database | PostgreSQL License |
| BlueZ | Bluetooth | GPL-2.0-or-later |
| BlueALSA | Bluetooth sound | MIT |

## Libraries

The builds download these. The full licence texts are in the finished parts: in the images under `/licenses`, and in the speaker package as `/usr/share/doc/motif-node/THIRD_PARTY_NOTICES`.

### Server and speaker software (Go)

| Module | Licence |
|---|---|
| github.com/apapsch/go-jsonmerge/v2 | MIT |
| github.com/brutella/dnssd | MIT |
| github.com/coder/websocket | ISC |
| github.com/godbus/dbus/v5 | BSD-2-Clause |
| github.com/google/uuid | BSD-3-Clause |
| github.com/jackc/pgpassfile | MIT |
| github.com/jackc/pgservicefile | MIT |
| github.com/jackc/pgx/v5 | MIT |
| github.com/jackc/puddle/v2 | MIT |
| github.com/mfridman/interpolate | MIT |
| github.com/miekg/dns | BSD-3-Clause |
| github.com/moby/sys/mountinfo | Apache-2.0 |
| github.com/oapi-codegen/runtime | Apache-2.0 |
| github.com/pressly/goose/v3 | MIT |
| github.com/vishvananda/netlink | Apache-2.0 |
| github.com/vishvananda/netns | Apache-2.0 |
| go.uber.org/multierr | MIT |
| golang.org/x/crypto | BSD-3-Clause |
| golang.org/x/image | BSD-3-Clause |
| golang.org/x/net | BSD-3-Clause |
| golang.org/x/sync | BSD-3-Clause |
| golang.org/x/sys | BSD-3-Clause |
| golang.org/x/sys/unix | BSD-3-Clause |
| golang.org/x/term | BSD-3-Clause |
| golang.org/x/text | BSD-3-Clause |
| golang.org/x/time/rate | BSD-3-Clause |
| gopkg.in/natefinch/lumberjack.v2 | MIT |
| gopkg.in/yaml.v3 | MIT |
| Go standard library and runtime | BSD-3-Clause |

### Web interface (npm)

| Package | Version | Licence |
|---|---|---|
| @formatjs/fast-memoize | 3.1.8 | MIT |
| @formatjs/icu-messageformat-parser | 3.5.23 | MIT |
| @formatjs/icu-skeleton-parser | 2.1.13 | MIT |
| @formatjs/intl | 6.2.1 | MIT |
| @internationalized/date | 3.12.4 | Apache-2.0 |
| @internationalized/number | 3.6.9 | Apache-2.0 |
| @internationalized/string | 3.2.10 | Apache-2.0 |
| @react-types/shared | 3.37.0 | Apache-2.0 |
| @remix-run/route-pattern | 0.22.1 | MIT |
| @swc/helpers | 0.5.24 | Apache-2.0 |
| @types/react | 19.3.3 | MIT |
| aria-hidden | 1.2.6 | MIT |
| client-only | 0.0.1 | MIT |
| clsx | 2.1.1 | MIT |
| cookie-es | 3.1.1 | MIT |
| csstype | 3.2.4 | MIT |
| intl-messageformat | 12.2.1 | BSD-3-Clause |
| openapi-fetch | 0.17.0 | MIT |
| openapi-typescript-helpers | 0.1.0 | MIT |
| react | 19.3.1 | MIT |
| react-aria | 3.53.1 | Apache-2.0 |
| react-aria-components | 1.22.1 | Apache-2.0 |
| react-dom | 19.3.1 | MIT |
| react-intl | 12.2.2 | BSD-3-Clause |
| react-router | 8.5.3 | MIT |
| react-stately | 3.51.0 | Apache-2.0 |
| scheduler | 0.28.0 | MIT |
| tslib | 2.9.1 | 0BSD |
| use-sync-external-store | 1.7.0 | MIT |
