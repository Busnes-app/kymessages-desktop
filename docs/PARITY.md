# Parity with the Android app

Compared with KyMessages-for-Android at `e238ff8`. Edits and device checks follow the E2EE
spec of KyMessages-Native at `936795b4`. Update this with every change to a row.

| Feature | Linux | Notes |
| --- | --- | --- |
| Krotri Account sign-in | missing | There is no design for it on Linux yet. The app says so. |
| Self-hosted server in the Krotri build | done | Second choice. Refuses `krotri.app` and names under it. |
| Password sign-in, second step, recovery code | done | Self-hosted servers, in both builds |
| Pairing with a code or link | done | Pasted. Scanning with a camera is missing. |
| Organisation (SSO) sign-in | partial | Pair from the web app instead, as Android offers |
| Offline demo | done | Files work in it here |
| Channels and direct messages | done | |
| Send, reply, react, delete, load older | done | |
| Edit | done | Versions as in the spec, with its vectors. An edit of a message that changed meanwhile asks first. |
| Threads | done | A message with its replies. The server has only `reply_to`. |
| Encrypted files | done | Up to the server's limit |
| Image previews in the chat | missing | Files are saved, not shown |
| Drafts per chat | partial | Kept while the app runs and the account is signed in |
| Encryption set-up, recovery key | done | Published once the user confirms that the key is saved |
| Sign out, also offline | done | An unfinished removal is kept in the password store and finished by the next verified device here. If the store refuses, nothing is removed and it can be tried again |
| Verify a device | done | Shows a QR code; the code is pasted to join. Camera scanning is missing. |
| Safety numbers, contact key changes | done | |
| Search on the device | done | |
| New-message notifications | partial | While the app runs, which it can go on doing after its window closes. No UnifiedPush. |
| Unlock keys with the device lock | missing | The desktop's password store guards them |
| Certificate pins from pairing | done | |
| Themes and light, dark or system | done | |
| Voice and video calls, ringing | missing | Hidden; see below |

## Calls

Calls are not in this app. There is no call button, and the package asks for no camera or microphone.

The route looked at is the LiveKit Rust SDK (Apache 2.0) beside vodozemac in `native/`. Its frame
cryptor is the one Android uses, and its `libwebrtc` crate also covers direct calls. Two of the
cryptor settings Android uses, the 256-bit key size and `discardFrameWhenCryptorNotReady`, are not in
version 0.15.0. Also to do: call signalling and key rotation with the server's vectors, audio and
video through PipeWire, screen sharing through the portal, ringing, and pinning the prebuilt WebRTC
(156 MB for x86_64, 172 MB for arm64) in the Flatpak manifest.
