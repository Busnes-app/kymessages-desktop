# Krotri Chat / KyMessages for Linux

A native chat app for Linux desktops and phones: Qt 6, QML and Kirigami over a Go core. One
codebase builds two brands: **Krotri Chat** (hosted, the default) and **KyMessages** (self-hosted).
It speaks the [KyMessages-Native](https://github.com/Busnes-app/KyMessages-Native) server's
existing protocol and end-to-end encryption, and never changes them.

## Layout

| Path | Owns |
| --- | --- |
| `native/kymessages-crypto` | vodozemac 0.11.2 (Olm and Megolm) behind a small C interface. Rust. |
| `core/vodo` | Go over that C interface. |
| `core/e2eeid` | **Byte copies** from the server: identities, recovery keys, signatures, vectors. `scripts/check-drift.sh` compares them. |
| `core/crypto` | The encryption engine: devices, identity, room keys, backup, trust, files. |
| `core/api` | The server's HTTP and WebSocket client, TLS floor and sign-in. |
| `core/chat` | Rooms, messages, files, search and read marks over `api` and `crypto`. |
| `core/store` | Local data: in memory, or AES-256-GCM sealed files whose key is in the Secret Service. |
| `core/memserver`, `core/demo` | A server in memory, for the offline demo and the tests. |
| `core/session` | The app without a screen: accounts, sync loop, and every call and event the UI has. |
| `core/capi` | `session` as a C library; all values are JSON. |
| `app` | The UI. `Core` (calls and events), `Theme`, `RowModel`, and `qml/`. `Main.qml` picks the layout. |
| `packaging` | `app-id.json` (the IDs), `brand/` (which brand), `flatpak/` (templates for the manifest and metadata, icons). |
| `tests` | UI tests over the real core and its demo, the tests that keep the two apps apart, and the screenshot tool. |

## Commands

Everything runs in `org.kde.Sdk` 6.11 with its Go and Rust extensions; the host needs only
`flatpak`. `FLATPAK_USER_DIR` picks another installation.

| Command | Does |
| --- | --- |
| `scripts/test-core.sh` | Builds the Rust library; gofmt, vet and tests, with the race detector, for every build of the core. |
| `scripts/build.sh krotri`, `scripts/build.sh ky` | Builds the app in `build/<brand>` and runs its UI tests. |
| `scripts/sdk.sh scripts/test-server.sh <KyMessages-Native>` | Tests the core against a real server on loopback, with throwaway data. `--tls` tests the Krotri build over https. |
| `scripts/sdk.sh scripts/check-metadata.sh` | Validates the desktop entry, metainfo and manifest of both apps, and their exact names. |
| `scripts/screenshots.sh <folder>` | Draws every page at 1280x800 and 360x720, light and dark. Look at them after a UI change. |
| `scripts/check-drift.sh <KyMessages-Native>` | Compares the copied code and vectors with the server's. |
| `scripts/sdk.sh scripts/extract-messages.sh` | Updates `po/kymessages.pot`. |
| `scripts/sdk.sh python3 scripts/flatpak-sources.py` | Updates the pinned Flatpak sources after a dependency change. |
| `packaging/flatpak/build.sh <file>` | Builds the bundle. `KY_BRAND=ky` for the self-hosted brand. |

## Rules

- **No new cryptography and no wire changes.** Port what the server repository has, with its
  vectors, and fix differences there first.
- **`core` knows nothing of Qt**, and everything the UI can do goes through `session.Call`.
- **Krotri Account sign-in does not exist here.** Handing its keyring to a Linux app has no approved
  design. The Krotri build says so. Do not add a custom URL scheme or a loopback listener for it.
- **The Krotri build signs in to self-hosted servers too, as the second choice.** It is the Ky build's
  sign-in with one check more: `api.IsKrotri` refuses `krotri.app` and every name under it, typed or
  from a pairing code, so that nobody enters a Krotri password there. The app always shows which
  server an account is on. `session.Hosted` is the one switch between the builds.
- **The test path stays out of releases.** Only the tag `kylocaltest` (CMake `KY_LOCAL_TEST`)
  allows `http://` to loopback, and a Krotri build with it does not compile. Test a Krotri build with
  `test-server.sh --tls`, which needs no switch in the app.
- **Secrets go to the Secret Service or stay in memory.** Never write one to a file or a log. With
  no Secret Service nothing is saved, and the app says so.
- **A new identity is published only after its recovery key is saved.** `setup` prepares it in memory,
  `confirmSetup` publishes it, and leaving the page calls `cancelSetup`.
- **A sign-out that could not remove its device leaves a note.** The keyring keeps the server, user ID and
  device ID, and nothing else of the account, until a verified device of that account has finished the removal
  (`retirement` in `core/session/keyring.go`). Every way to erase an account notes its
  device first, and only then removes its files. While the keyring refuses the note, files and key stay, and
  the account is `expired` until a `signOut` succeeds. Erase through `forget`; add a new way out to
  `TestFilesStayUntilTheNoteIsSaved`.
- **A refused sign-out leaves a marker.** When its removal here fails, `SignOut` puts the empty file `signed-out` in
  the account's folder. `Restore` then treats the account as ended, and a new sign-in takes the marker away.
- **A pairing code goes only to its own server.** `api.Pair` refuses a client for another origin or pin.
- **A journal drops only a cut-off last record.** Anything else that does not fit is `store.ErrDamaged`,
  and the file stays as it is.
- **A secret on screen ends with its place.** Passwords, codes and recovery keys are cleared when they
  are sent, cancelled, left, or their window is hidden, and copied with `Core.copy(text, true)`. Add
  each new one to `ui.secretsEndWithTheirPlace`.
- **Prove first, then keep it or say it.** The server is not trusted. The engine pins a device, raises a
  mark or stores a count only from data whose signature it checked, and refused mail leaves no trace. A first sight is pinned by a message sent or read, or by the user's
  own check, never by looking at a safety number.
  "Verified" is the check that sending makes (`judge` in `core/crypto/engine.go`); one that could not
  be finished is `unchecked`, neither yes nor no. See `hostile_test.go` and `verified_test.go` there.
- **Text that is kept keeps its version.** Every way to show, search or announce held text goes through
  `chat.Engine.view`. `core/crypto/testdata/edit_versions.json` is the server repository's file.
- **A failed request loses no work.** `session.step` puts back what it did not finish, and `ky_call`
  always says whether an answer will come.
- **Enter does what the button does**, under the same `enabled`. A field's `onAccepted` checks it. Add
  each new form to `ui.enterAsksLikeTheButton`.
- **Notifications say only that there are messages.** No sender, chat or text.
- **There are no calls.** No call control, and no camera or microphone permission. See
  `docs/PARITY.md`. Never ship a call that is not encrypted end to end.
- **Nothing of one account reaches the next.** A page that remembers something is made anew for each
  account, `Core` drops the calls still waiting, and `session` emits nothing about a closed account.
  `ui.accountsShareNothing` looks through the whole window, so give it anything new that is kept.
- **What the core returns is the caller's own.** Copy slices and maps that a cache also holds.
- **Refuse before uploading.** Check everything that would stop a message before its first file leaves.
- **Names are not proof.** Show the server's display name beside the authenticated user ID.
- **The two brands are two apps that share nothing.** They can be installed and run side by side.
  `packaging/app-id.json` is the one place for their IDs; `packaging/brand/brand.cmake` makes the rest
  from it, and the code uses `KY_APP_ID` and `KY_EXECUTABLE`. Only tests and checks spell the names out,
  so that a change is noticed. **An ID never changes after the first release:** people would lose their
  data and updates.

  | | Krotri Chat | KyMessages |
  | --- | --- | --- |
  | Flatpak, D-Bus, desktop entry, AppStream, icon, keyring service | `com.krotri.chat` | `com.kysecurity.chat` |
  | Folder in the data, settings and cache folders | `com.krotri.chat` | `com.kysecurity.chat` |
  | Executable and notification component | `krotri-chat` | `kymessages` |

  Whatever the app newly keeps, or shows to others on the machine, needs the ID in its name. The tests
  `twoapps` and `installed`, `scripts/check-metadata.sh` and `packaging/flatpak/check-app.sh` hold this.
- **Otherwise the brand changes the default theme and the sign-in page only.** Theme values and brand
  files are copies from ky-ui.
- **Phones count.** Every page works at 360x720 and 720x360, with 44px targets, no sideways
  scrolling, and nothing that needs hover, a right click or a tray. `ui.everyPageFits` checks it.
- Texts go through `i18n()`. Update `po/kymessages.pot` with them.
- Update `CHANGELOG.md`, `README.md` and `docs/PARITY.md` when what they say changes.
