# FerrumFix

A download manager for [FerrumNix](https://github.com/Bitpainter75/FerrumNix), running as a plugin in a container of its own next to it.

- **Packages of links:** paste any text that contains links, FerrumFix picks them out and loads them into a folder of their own.
- **Hosters:** accounts at Real-Debrid, AllDebrid, Premiumize.me, TorBox, Debrid-Link, 1fichier and Rapidgator, entered on the page Hosters of the downloads. Links go to these services in an order you choose; if one fails, the next one tries. Other links are loaded directly.
- **Protected links:** links of link protection services with a captcha (keeplinks.org, filecrypt.cc and others) wait until you solve them in your browser; a bookmarklet brings the links of the solved page back into the same package.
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

## Status

Young and growing. Planned next: sending links from the browser and from the phone, torrents through Real-Debrid, and scripts for further hosters.

Please only download what you are allowed to.

## License

AGPL-3.0-or-later. Third-party components and their licenses are listed in [THIRD-PARTY-NOTICES.txt](THIRD-PARTY-NOTICES.txt).

To be transparent: yes, I use AI to support my development workflow, as in FerrumPix, FerrumKix and FerrumNix.
