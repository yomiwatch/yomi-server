# yomi-server

Yomi's media server (Go).
The TV app ([yomi-tv](https://github.com/yomiwatch/yomi-tv)) plays movies and series from it;
the pairing service ([yomi-connect](https://github.com/yomiwatch/yomi-connect)) gives the server
its own https address with a certificate and pairs TV and server with a code.

**Installing and using Yomi:** see [yomi.watch/docs](https://yomi.watch/docs)
(source: [yomiwatch/docs](https://github.com/yomiwatch/docs)), starting with
[Unraid](https://yomi.watch/docs/unraid), [Docker Compose](https://yomi.watch/docs/docker) or the
[Linux binary](https://yomi.watch/docs/linux).

## Development

```sh
YOMI_ADVERTISE_IP=$(ipconfig getifaddr en0) docker compose up --build
```

builds the image from this checkout and serves the admin screen at `http://localhost:8098/admin/`.

- [docs/development.md](docs/development.md): building, running and testing the server and its web UIs
- [docs/releasing.md](docs/releasing.md): publishing a release, signing and the image
- [docs/api.md](docs/api.md): the TV, web and admin API, events and error codes
- [docs/design.md](docs/design.md): design decisions and why

## License

Yomi Server is licensed under the [GNU Affero General Public License v3.0](LICENSE)
(AGPL-3.0). If you run a modified version of the server for others over a network, you must
offer them its source code.

The code it shares with Yomi Connect and the TV app comes from two SDKs under the Mozilla Public
License 2.0, which is compatible with the AGPL:
[yomi-connect-sdk-go](https://github.com/yomiwatch/yomi-connect-sdk-go) and
[yomi-sdk-typescript](https://github.com/yomiwatch/yomi-sdk-typescript). The Docker image also ships jellyfin-ffmpeg, which is licensed under the GPL.
