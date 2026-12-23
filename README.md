# Krotri Chat for Linux

A native, end-to-end encrypted chat app for Linux desktops and phones. It is written with Qt 6 and
Kirigami, and one package fits Plasma, GNOME, Plasma Mobile and Phosh.

- Channels, direct messages, replies, threads and reactions
- Encrypted files
- Device verification by code or recovery key, and safety numbers to compare with people
- Search that never leaves the device
- Notifications that never show who wrote or what
- Local data encrypted, with its key in your desktop's password store

## Two builds

| | Krotri Chat | KyMessages |
| --- | --- | --- |
| Krotri Account | **not available on Linux yet** | not offered |
| Your own [KyMessages server](https://github.com/Busnes-app/KyMessages-Native) | second choice on the first page | yes |
| Build | `KY_BRAND=krotri` (default) | `KY_BRAND=ky` |
| Demo | yes | yes |
| App ID | `com.krotri.chat` | `com.kysecurity.chat` |
| Command | `krotri-chat` | `kymessages` |

They are two apps. You can install both, and neither sees the other's accounts, settings or files.

You sign in to your own server with a password and a second step, or with a pairing code from its web
app. The address must use https. Krotri Chat refuses `krotri.app` addresses there, so that nobody
types a Krotri password into the wrong form.

The demo needs no account. It runs on sample chats in memory: nothing is sent or saved.

Voice and video calls are not in this app yet. [docs/PARITY.md](docs/PARITY.md) compares it with
the Android app.

## Build

You need Flatpak, with these from Flathub:

```sh
flatpak install --user flathub org.kde.Sdk//6.11 org.kde.Platform//6.11 org.flatpak.Builder \
  org.freedesktop.Sdk.Extension.golang//25.08 org.freedesktop.Sdk.Extension.rust-stable//25.08
packaging/flatpak/build.sh krotri-chat.flatpak   # KY_BRAND=ky for KyMessages
flatpak install --user krotri-chat.flatpak
```

[AGENTS.md](AGENTS.md) has the layout, the test commands and the rules for changes.

## License

MIT, see [LICENSE](LICENSE). The bundled fonts are under the SIL Open Font License, the icons
(Lucide) under ISC, and vodozemac under Apache 2.0.
