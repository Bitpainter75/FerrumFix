# FerrumFix

A download manager for [FerrumNix](https://github.com/Bitpainter75/FerrumNix), running as a plugin in a container of its own next to it.

- **Packages of links:** paste any text that contains links, FerrumFix picks them out and loads them into a folder of their own.
- **Hosters:** accounts at Real-Debrid, AllDebrid, Premiumize.me, TorBox, Debrid-Link, 1fichier and Rapidgator, entered on the page Hosters of the downloads. Links go to these services in an order you choose; if one fails, the next one tries. Other links are loaded directly.
- **Protected links:** links of link protection services with a captcha (keeplinks.org, filecrypt.cc and others) wait until you solve them in your browser; a bookmarklet brings the links of the solved page back into the same package.
- **Videos:** links to video portals and media libraries (ARD, ZDF, arte, 3sat and many more) are loaded with [yt-dlp](https://github.com/yt-dlp/yt-dlp), picture and sound together as MP4 or MKV (for YouTube with the sound as an additional MP3), if you put yt-dlp into the data folder of the plugin yourself (see below). FerrumFix never ships or downloads yt-dlp. Videos protected by DRM cannot be loaded.
- **Resume:** interrupted downloads continue where they stopped, also after a restart, if the server allows it. Failed downloads are retried.
- **Extract:** ZIP, 7z and RAR archives, also split into parts and protected by a password, are extracted afterwards. A list of passwords is tried one after the other.
- **Limits:** number of downloads at the same time and a speed limit.
- **Lists:** active and finished downloads on pages of their own; finished entries can be removed from the list, the files stay.
- **FerrumNix:** a tile in the overview, notifications when a package is done or failed, the access data of the hosters stored encrypted by FerrumNix and never shown again.

## Install

Add the service to the compose setup of FerrumNix, see [`deploy/docker-compose.ferrumfix.yml`](deploy/docker-compose.ferrumfix.yml). The folder mounted at `/downloads` is where files end up; the user with `PUID` and `PGID` needs write access to it. Read the pairing code with `docker compose logs ferrumfix` and pair the plugin in FerrumNix under **Settings**, **Plugins** with the address `http://ferrumfix:8080`.

| Variable | Meaning | Default |
|---|---|---|
| `FERRUMFIX_DOWNLOADS` | Folder for the downloads | `/downloads` |
| `FERRUMFIX_DATA` | Data folder of the plugin (pairing, queue) | `/data` |
| `FERRUMFIX_LISTEN` | Address the plugin listens on | `:8080` |
| `FERRUMNIX_URL` | Address of FerrumNix in the internal network | `http://ferrumnix:8080` |

### Videos with yt-dlp

FerrumFix does not include yt-dlp. To load videos, download the file `yt-dlp_musllinux` (on ARM: `yt-dlp_musllinux_aarch64`) from the [official releases](https://github.com/yt-dlp/yt-dlp/releases) and put it into the folder `tools` inside the data folder of the plugin (`/data/tools` in the container), either under this name or as `yt-dlp`. Optionally put `deno` (the Linux build for musl or a static build) next to it; without it YouTube may be limited. The settings of the downloads show what was found, its version, and offer to allow running the file if it is not executable. ffmpeg, needed to join picture and sound, is part of the image. You are responsible for what you download.

## Status

Young and growing. Planned next: sending links from the browser and from the phone, torrents through Real-Debrid, and scripts for further hosters.

Please only download what you are allowed to.

## License

AGPL-3.0-or-later. Third-party components and their licenses are listed in [THIRD-PARTY-NOTICES.txt](THIRD-PARTY-NOTICES.txt).

To be transparent: yes, I use AI to support my development workflow, as in FerrumPix, FerrumKix and FerrumNix.
