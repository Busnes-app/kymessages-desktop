package session

import (
	"testing"

	"github.com/zalando/go-keyring"
)

// KyMessages and Krotri Chat on one desktop share a password store, but no secret in it.
func TestTheTwoAppsKeepTheirOwnSecret(t *testing.T) {
	keyring.MockInit()
	apps := map[string]Vault{}
	for _, id := range []string{"com.kysecurity.chat", "com.krotri.chat"} {
		apps[id] = New(Config{AppID: id, DataDir: t.TempDir()}, nil).cfg.Vault
	}
	ky, krotri := apps["com.kysecurity.chat"], apps["com.krotri.chat"]
	holds := func(v Vault, want string) {
		t.Helper()
		if got, err := v.Load(); got != want || err != nil {
			t.Errorf("holds %q, %v; want %q", got, err, want)
		}
	}
	if err := ky.Save("ky's"); err != nil {
		t.Fatal(err)
	}
	holds(krotri, "")
	if err := krotri.Save("krotri's"); err != nil {
		t.Fatal(err)
	}
	holds(ky, "ky's")
	if err := krotri.Clear(); err != nil {
		t.Fatal(err)
	}
	holds(ky, "ky's")
	holds(krotri, "")
	if got, err := keyring.Get("com.kysecurity.chat", "account"); got != "ky's" || err != nil {
		t.Errorf("the secret is not under the app's ID: %q, %v", got, err)
	}
}
