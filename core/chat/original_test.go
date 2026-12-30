package chat

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Busnes-app/kymessages-desktop/core/crypto"
)

// An edit its sender's devices vouch for takes files only from an original they vouch for too.
func TestAProvenEditTakesFilesOnlyFromAProvenOriginal(t *testing.T) {
	ref := strings.Repeat("a", 43)
	edit := crypto.Inner{Type: "edit", Original: json.RawMessage(`{"kind":"e5","ref":"` + ref + `","files":1}`)}
	first := crypto.Inner{Type: "attachment", Ref: ref, Files: json.RawMessage(`[{}]`)}
	for _, c := range []struct {
		edit, original crypto.Opened
		ok             bool
	}{
		{crypto.Opened{Inner: edit, Authenticated: true}, crypto.Opened{Inner: first, Authenticated: true}, true},
		{crypto.Opened{Inner: edit, Authenticated: true}, crypto.Opened{Inner: first, Restored: true}, true},
		{crypto.Opened{Inner: edit, Authenticated: true}, crypto.Opened{Inner: first}, false},
		{crypto.Opened{Inner: edit}, crypto.Opened{Inner: first}, true}, // shown as not vouched anyway
	} {
		accept, needed := needsOriginal(c.edit)
		if !needed {
			t.Fatal("an edit with files needs its original")
		}
		err := accept(c.original)
		var refused *crypto.MessageError
		if c.ok != (err == nil) || !c.ok && (!errors.As(err, &refused) || !errors.Is(err, errUnproven)) {
			t.Errorf("edit %+v, original %+v: %v", c.edit.Proven(), c.original.Proven(), err)
		}
	}
}
