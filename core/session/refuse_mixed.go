//go:build !ky && kylocaltest

package session

// The Krotri build must never reach a local test server, so the two tags do not build together.
var _ = the_kylocaltest_tag_needs_the_ky_tag
