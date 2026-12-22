//go:build !kylocaltest

package api

// Plain HTTP is never allowed. The test build that allows it on loopback has the tag kylocaltest.
const loopbackHTTP = false
