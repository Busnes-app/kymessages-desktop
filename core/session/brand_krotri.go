//go:build !ky

package session

// Hosted: this is the Krotri build. Krotri accounts sign in through the hosted service, which has no
// approved way to hand an account's keys to a Linux app yet, so the app says so. A server of the
// user's own works as in the Ky build, but an address of the hosted service is refused there.
const Hosted = true
