package crypto

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/Busnes-app/ky-primitives/hybridsig"
	"github.com/Busnes-app/ky-primitives/xwing"

	"github.com/Busnes-app/kymessages-desktop/core/e2eeid"
	"github.com/Busnes-app/kymessages-desktop/core/vodo"
)

const (
	org     = "org_test"
	dana    = "a_dana"
	danaBot = "bot_dana"
)

type world struct {
	t    *testing.T
	priv *hybridsig.PrivateKey
}

func newWorld(t *testing.T) world {
	k, err := hybridsig.Generate()
	if err != nil {
		t.Fatal(err)
	}
	return world{t, k}
}

func (w world) sign(domain string, msg []byte) string {
	s, err := w.priv.Sign(domain, msg)
	if err != nil {
		w.t.Fatal(err)
	}
	return b64(s)
}

func (w world) master(l *DeviceList) map[string]MasterKey {
	return map[string]MasterKey{dana: {Version: 1, MasterKey: publicText(w.priv),
		SelfSignature: w.sign(e2eeid.DomainMaster, e2eeid.MasterSelfMessage(org, dana, w.priv.Public())), DeviceList: l}}
}

func (w world) list(epoch int64, ids ...string) *DeviceList {
	msg, err := e2eeid.DeviceListMessage(org, dana, 1, epoch, ids)
	if err != nil {
		w.t.Fatal(err)
	}
	return &DeviceList{epoch, ids, w.sign(e2eeid.DomainDeviceList, msg)}
}

// device returns one device signed with its X-Wing key and the same device signed without.
func (w world) device(id string) (v3, v2 DeviceKeys) {
	a, err := vodo.NewAccount()
	if err != nil {
		w.t.Fatal(err)
	}
	defer a.Close()
	c, _ := a.Curve25519()
	e, _ := a.Ed25519()
	self, _ := a.Sign(deviceSelfText(dana, id, c, e))
	x, _ := xwing.Generate()
	pub := x.Public().Bytes()
	v2 = DeviceKeys{id, c, e, self, w.sign(e2eeid.DomainDevice, e2eeid.DeviceMessage(org, dana, id, c, e)), ""}
	v3 = DeviceKeys{id, c, e, self, w.sign(e2eeid.DomainDeviceV3, e2eeid.DeviceMessageV3(org, dana, id, c, e, pub)), b64(pub)}
	return v3, v2
}

func (w world) bot(epoch int64, ds ...e2eeid.BotDevice) map[string]BotDevices {
	msg, err := e2eeid.BotDevicesMessage(org, dana, 1, danaBot, epoch, ds)
	if err != nil {
		w.t.Fatal(err)
	}
	return map[string]BotDevices{danaBot: {dana, 1, epoch, ds, w.sign(e2eeid.BotDevicesDomain(ds), msg)}}
}

func devs(ds ...DeviceKeys) map[string][]DeviceKeys { return map[string][]DeviceKeys{dana: ds} }

// TestTrustScenarios runs every scenario shared with the web, bot and Android clients.
func TestTrustScenarios(t *testing.T) {
	raw, err := os.ReadFile("testdata/trust_scenarios.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Scenarios []struct {
			Name   string
			Expect map[string]bool
		}
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	if len(file.Scenarios) < 12 {
		t.Fatalf("only %d scenarios", len(file.Scenarios))
	}
	for _, sc := range file.Scenarios {
		t.Run(sc.Name, func(t *testing.T) {
			got := runScenario(t, sc.Name)
			for k, want := range sc.Expect {
				if have, ok := got[k]; !ok || have != want {
					t.Errorf("%s = %v (reported %v), want %v", k, have, ok, want)
				}
			}
		})
	}
}

func runScenario(t *testing.T, name string) map[string]bool {
	w := newWorld(t)
	d1, d1Legacy := w.device("d1")
	d2, _ := w.device("d2")
	b3, _ := w.device("bd1")
	botPQ := e2eeid.BotDevice{DeviceID: "bd1", Curve25519: b3.Curve25519, Ed25519: b3.Ed25519, XWingKey: b3.XWingKey}
	botOld := botPQ
	botOld.XWingKey = ""
	st := &Trust{}
	st.init()
	ask := func(users []string, batches ...KeyBatch) map[string]bool {
		for i := range batches {
			batches[i].TenantID = org
		}
		ev, err := evaluate(org, users, batches, st)
		if err != nil {
			t.Fatal(err)
		}
		ev.commit(st)
		out := map[string]bool{"d1_gets_key": false, "d2_gets_key": false, "bot_gets_key": false}
		for _, x := range ev.targets {
			switch x.UserID + x.DeviceID {
			case dana + "d1":
				out["d1_gets_key"] = true
			case dana + "d2":
				out["d2_gets_key"] = true
			case danaBot + "bd1":
				out["bot_gets_key"] = true
			}
		}
		return out
	}
	both := []string{dana, danaBot}
	switch name {
	case "removal_seen_late":
		return ask(both, KeyBatch{Devices: devs(d1, d2), MasterKeys: w.master(w.list(1, "d1", "d2"))},
			KeyBatch{MasterKeys: w.master(w.list(2, "d1")), BotDevices: w.bot(1, botPQ)})
	case "stale_list_in_later_batch":
		return ask(both, KeyBatch{Devices: devs(d1, d2), MasterKeys: w.master(w.list(2, "d1"))},
			KeyBatch{MasterKeys: w.master(w.list(1, "d1", "d2")), BotDevices: w.bot(1, botPQ)})
	case "identity_conflict_across_batches":
		st.Pins[dana] = fingerprintHex(w.priv.Public())
		o := newWorld(t)
		got := ask(both, KeyBatch{Devices: devs(d1), MasterKeys: w.master(w.list(1, "d1"))},
			KeyBatch{MasterKeys: o.master(o.list(1, "d1")), BotDevices: o.bot(1, botPQ)})
		if st.Pending[dana].Candidate != fingerprintHex(o.priv.Public()) {
			t.Error("the conflict was not kept for the user to see")
		}
		return got
	case "delisted_fresh_mail", "delisted_delayed_mail":
		// The server refuses fresh mail from a removed device, so no client reads any. Delayed mail
		// is read unless it shows other keys than the pinned ones, and nobody vouches for its key.
		// TestMailFromARemovedDeviceIsNotAuthenticated sends some.
		sent := name == "delisted_delayed_mail"
		ev, err := evaluate(org, []string{dana}, []KeyBatch{{TenantID: org, Devices: devs(d1, d2), MasterKeys: w.master(w.list(2, "d1"))}}, st)
		if err != nil {
			t.Fatal(err)
		}
		full, v := &State{}, &verdict{evaluation: ev, tenant: org}
		full.init()
		if !v.vouchFor(full, dana, d1) || v.vouchFor(full, dana, d2) {
			t.Error("a key is vouched for by more or less than the current list")
		}
		return map[string]bool{"sent": sent, "readable": sent && matchesPin(full, dana, d2.DeviceID, d2.Curve25519, d2.Ed25519)}
	case "pq_key_stripped":
		d1.XWingKey = ""
		return ask([]string{dana}, KeyBatch{Devices: devs(d1, d2), MasterKeys: w.master(w.list(1, "d1", "d2"))})
	case "pq_key_swapped":
		d1.XWingKey = b3.XWingKey
		return ask([]string{dana}, KeyBatch{Devices: devs(d1, d2), MasterKeys: w.master(w.list(1, "d1", "d2"))})
	case "pq_downgrade_after_seen":
		l := w.master(w.list(1, "d1", "d2"))
		ask([]string{dana}, KeyBatch{Devices: devs(d1, d2), MasterKeys: l})
		return ask([]string{dana}, KeyBatch{Devices: devs(d1Legacy, d2), MasterKeys: l})
	case "pq_legacy_device":
		return ask([]string{dana}, KeyBatch{Devices: devs(d1Legacy, d2), MasterKeys: w.master(w.list(1, "d1", "d2"))})
	case "pq_bot_key_stripped":
		b := w.bot(1, botPQ)
		b[danaBot].Devices[0].XWingKey = ""
		return ask([]string{danaBot}, KeyBatch{Devices: devs(d1), MasterKeys: w.master(w.list(1, "d1")), BotDevices: b})
	case "pq_bot_downgrade_after_seen":
		l := w.master(w.list(1, "d1"))
		ask([]string{danaBot}, KeyBatch{MasterKeys: l, BotDevices: w.bot(1, botPQ)})
		return ask([]string{danaBot}, KeyBatch{MasterKeys: l, BotDevices: w.bot(2, botOld)})
	case "pq_bot_legacy":
		return ask([]string{danaBot}, KeyBatch{MasterKeys: w.master(w.list(1, "d1")), BotDevices: w.bot(1, botOld)})
	}
	t.Fatalf("no such scenario: %s", name)
	return nil
}

func TestListRollbackAndForkBlock(t *testing.T) {
	w := newWorld(t)
	d1, _ := w.device("d1")
	d2, _ := w.device("d2")
	st := &Trust{}
	st.init()
	ask := func(l *DeviceList) int {
		ev, err := evaluate(org, []string{dana}, []KeyBatch{{TenantID: org, Devices: devs(d1, d2), MasterKeys: w.master(l)}}, st)
		if err != nil {
			t.Fatal(err)
		}
		ev.commit(st)
		return len(ev.targets)
	}
	for i, c := range []struct {
		l    *DeviceList
		want int
	}{
		{w.list(5, "d1", "d2"), 2},
		{w.list(4, "d1", "d2"), 0}, // rollback
		{nil, 0},                   // omitted once seen
		{w.list(5, "d1", "d2"), 2},
		{w.list(5, "d1"), 0},       // fork
		{w.list(5, "d1", "d2"), 0}, // stays a fork at this epoch
		{w.list(6, "d1"), 1},
	} {
		if got := ask(c.l); got != c.want {
			t.Errorf("step %d: %d devices, want %d", i, got, c.want)
		}
	}
	if _, err := evaluate("other", []string{dana}, []KeyBatch{{TenantID: org}}, st); err == nil {
		t.Error("another organisation's answer was taken")
	}
}
