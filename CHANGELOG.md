# Changelog

## 0.1.0 (unreleased)

First native version for Linux desktops and phones.

- Channels, direct messages, replies, threads, reactions, edits, deletions and encrypted files.
- Encryption set-up, recovery key, device verification by code, safety numbers, and warnings when
  a contact's key changes. Nothing is set up until you confirm that you saved the recovery key.
- Signing out works offline. The next verified device of the account on this computer then finishes removing the old one.
  If the password store refuses the change, the messages stay, the app says so, and you can try again.
- Messages from a device that was removed stay readable and are shown as unverified.
- An edit never gives way to an older version, and saving over a message that changed meanwhile asks first.
- Search on the device, and notifications without names or text.
- Two apps from one source: Krotri Chat (`com.krotri.chat`, the default) and KyMessages
  (`com.kysecurity.chat`). They can be installed side by side and share nothing.
- Both sign in to a self-hosted KyMessages server with a password, a second step or a pairing code.
  In Krotri Chat this is "Use a self-hosted server", which refuses `krotri.app` addresses.
- The chat list and Settings show which server the account is on.
- Signing in with a Krotri Account is not available on Linux yet.
- No voice or video calls yet.
