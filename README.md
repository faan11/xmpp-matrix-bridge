# xmpp-matrix-bridge

A double-puppeting Matrix ↔ XMPP bridge, built on the
[mautrix-go bridgev2](https://github.com/mautrix/go) framework like
[mautrix-whatsapp](https://github.com/mautrix/whatsapp), with
[mellium](https://mellium.im/xmpp) for XMPP.

Each Matrix user logs in with their own XMPP account. Their XMPP chats appear
as Matrix rooms, contacts appear as Matrix "ghost" users, and with double
puppeting the messages they send from any other XMPP client (via carbons,
XEP-0280) show up in Matrix as sent by their own Matrix account.

See [ROADMAP.md](ROADMAP.md) for what works. Status: early, only 1:1 chats.

## Docker Compose

`docker-compose.yml` runs the bridge with a Postgres database. The container
works like mautrix-whatsapp's: it stops after creating the config, then after
creating the registration, so each can be handled.

The image is published on GitHub Container Registry for amd64, arm64 and
arm/v7, so it also runs on a Raspberry Pi (arm64 for a 64-bit OS on Pi 3/4/5,
arm/v7 for a 32-bit OS); Docker picks the right one:

    ghcr.io/faan11/xmpp-matrix-bridge:latest   # latest commit on master
    ghcr.io/faan11/xmpp-matrix-bridge:1.2.3    # git tag v1.2.3
    ghcr.io/faan11/xmpp-matrix-bridge:sha-<commit>

Only `docker-compose.yml`, `.env.example` and a `data/` folder are needed on the
machine that runs it. To build from source instead, use `docker compose build`.

1. `cp .env.example .env` and set `POSTGRES_PASSWORD`. Optionally set
   `BRIDGE_UID`/`BRIDGE_GID` to your own user, so you can edit `data/` without sudo.
2. `docker compose pull`, then `docker compose run --rm xmpp-matrix-bridge`: the
   first start copies [`config.example.yaml`](config.example.yaml) to
   `data/config.yaml` and stops. (Use `run --rm` for this step and step 4: with
   `up`, the restart policy would start the container again right away.)
3. Set Synapse's address, as seen from the bridge container, with
   `SYNAPSE_ADDRESS` in `.env` (or `homeserver.address` in the config), and edit
   `data/config.yaml`: at least `homeserver.domain`, `appservice.address` and
   `bridge.permissions`.
   * Synapse on the host: `SYNAPSE_ADDRESS=http://host.docker.internal:8008`,
     `appservice.address: http://localhost:29345` (the port is published on 127.0.0.1).
   * Synapse in another Compose project: uncomment the `networks` blocks in
     `docker-compose.yml`, then use `SYNAPSE_ADDRESS=http://<synapse service>:8008`
     and `appservice.address: http://xmpp-matrix-bridge:29345`.
   * Synapse elsewhere: `SYNAPSE_ADDRESS=https://matrix.example.com`.
4. `docker compose run --rm xmpp-matrix-bridge`: the second start writes
   `data/registration.yaml` and stops.
   Add it to `app_service_config_files` in Synapse's `homeserver.yaml` and restart Synapse.
5. For double puppeting, put the `as_token` from `data/registration.yaml` under
   `double_puppet.secrets` in `data/config.yaml` (`your.domain: as_token:<token>`, see
   [double puppeting](https://docs.mau.fi/bridges/general/double-puppeting.html)).
6. `docker compose up -d`, and `docker compose logs -f xmpp-matrix-bridge` to follow it.

Container parameters (environment variables):

* `SYNAPSE_ADDRESS`: overrides `homeserver.address`; when empty, the config value is used.
* `XMPPBRIDGE_DATABASE__URI`: set by the Compose file; it overrides `database.uri`
  in the config. It has no password in it: write it as
  `postgres://user@host/dbname?sslmode=disable`.
* `PGPASSWORD`: the Postgres password, set by the Compose file from
  `POSTGRES_PASSWORD`, so it only lives in `.env`. It may contain any character,
  which a password inside the URI could not (`/ # ? % @` and spaces break it).
* Any other option can be set as `XMPPBRIDGE_<SECTION>__<KEY>`, e.g.
  `XMPPBRIDGE_HOMESERVER__DOMAIN` (`env_config_prefix` in the config enables this).
* `UID`/`GID` (`BRIDGE_UID`/`BRIDGE_GID` in `.env`): owner of the files in `data/`.

Private CAs: if the XMPP server or Synapse uses a certificate from your own CA,
put the CA certificate (PEM, `.crt` extension) in a `certs/` folder and uncomment
the `./certs:/usr/local/share/ca-certificates:ro` volume. The container runs
`update-ca-certificates` at every start, so the bridge trusts it.

## Usage

Send `login` to the bridge bot (`@xmppbot:your.domain` by default) and give your
XMPP address and password. The bridge stores the password in its database to
reconnect.

To start a chat, send `start-chat bob@example.net` to the bot, or wait for a
message: rooms are created when messages arrive. Starting a chat with someone
who isn't in your contacts also sends them a contact request.

When someone adds you to their XMPP contacts, the bot tells you in its chat.
Answer with `accept bob@example.net` (which also adds them back) or
`deny bob@example.net`; `contact-requests` lists the pending ones.

Formatting is converted both ways: Matrix bold, italic, strikethrough, code,
code blocks and quotes become XMPP message styling (XEP-0393: `*bold*`,
`_italic_`, `~strike~`, `` `code` ``, ```` ``` ```` blocks, `>` quotes), which
Conversations, Dino, Gajim and Monal render, and the other way around.

### Message archive

If the XMPP server keeps a message archive (XEP-0313, most servers do):

* After every (re)connection the bridge fetches what was archived since the
  last message it bridged: messages received while it was offline (even if
  another client of yours got them) and messages you sent from other clients.
  Nothing is lost when the container restarts or the connection drops. The
  first login only records the current position.
* With `backfill.enabled` (on in `config.example.yaml`; set it in older
  configs), new rooms start with recent history, up to
  `backfill.max_initial_messages`. OMEMO-encrypted messages from history are
  left out: the bridge can only decrypt messages encrypted for it after it
  joined.

### OMEMO

With `network.omemo.enabled` (the default) the bridge supports OMEMO
encryption (XEP-0384 in the `eu.siacs.conversations.axolotl` version used by
Conversations, Dino, Gajim and Monal):

* After login it adds itself as one more OMEMO device of your XMPP account and
  publishes its keys. The log shows its device ID and fingerprint
  (`OMEMO is ready`).
* Messages and files (`aesgcm://` links, XEP-0454) that contacts, or your other
  clients, encrypt for the bridge's device are decrypted and bridged. A message
  that wasn't encrypted for the bridge shows up as a notice. That happens with
  messages sent before the bridge's device was known to the sender, or when the
  sender's client doesn't trust it.
* Messages to contacts that publish OMEMO devices are encrypted for their
  devices and for your other devices, and files are uploaded encrypted. If
  encryption fails, the message isn't sent unencrypted: Matrix shows the error.
* The bridge trusts all devices blindly. Clients that require manual
  verification (or that disabled blind trust) won't encrypt for the bridge
  until you trust its device there, using the fingerprint in the log.
* Messages are decrypted on the bridge. To keep them encrypted on the Matrix
  side too, enable end-to-bridge encryption (`encryption.allow` in the config).
* Logging out removes the bridge from the account's OMEMO devices.

## Build without Docker

The bridge framework links SQLite through cgo, so a C compiler is needed.

```sh
nix-shell          # on NixOS: provides go and gcc (see shell.nix)
./build.sh
```

`build.sh` sources `env.sh`, which keeps Go's module and build caches in
`.go/` inside the project. Tests don't need cgo:

```sh
. ./env.sh && go test ./pkg/...
```

Setup then follows the usual mautrix bridgev2 flow
([docs](https://docs.mau.fi/bridges/go/setup.html)): `./xmpp-matrix-bridge -e`
writes a default `config.yaml`, `./xmpp-matrix-bridge -g` writes
`registration.yaml`, then run `./xmpp-matrix-bridge`.

GitHub Actions (`.github/workflows/build.yml`) checks formatting, vets, tests
and builds the binary on every push and pull request, then builds the Docker
image for amd64, arm64 and arm/v7. On pushes it publishes the image to GHCR
and runs `--version` on each platform. The `Dockerfile` cross-compiles with
[xx](https://github.com/tonistiigi/xx), so ARM builds don't run the compiler under emulation.

## Layout

* `cmd/xmpp-matrix-bridge` – entry point
* `pkg/connector` – bridgev2 network connector: login, connection loop,
  XMPP → Matrix (`handlexmpp.go`) and Matrix → XMPP (`handlematrix.go`)
* `pkg/xmppclient` – XMPP client session on top of mellium: dialing,
  authentication, stanza decoding, IQ requests, HTTP upload
* `pkg/omemo` – OMEMO devices, sessions and encryption, on top of
  [go.mau.fi/libsignal](https://pkg.go.dev/go.mau.fi/libsignal); keys
  and sessions are stored in the bridge's database (`xmpp_omemo_*` tables)
* `pkg/xmppproto` – XML structures for the stanzas and XEPs used
* `pkg/xmppid` – mapping between JIDs/stanza IDs and bridgev2 IDs
