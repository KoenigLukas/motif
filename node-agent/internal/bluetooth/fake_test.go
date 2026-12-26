package bluetooth

import (
	"bufio"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// This file holds the fakes of BlueZ, BlueALSA and rfkill. They answer only
// what the contact test recorded on the lab Pi (testdata/contact): the
// initial objects, the error names, and the signal sequences of the
// transcript, which the tests replay in order.

const (
	peerAddr  = "11:22:33:44:55:66"
	peerPath  = dbus.ObjectPath("/org/bluez/hci0/dev_11_22_33_44_55_66")
	otherPath = dbus.ObjectPath("/org/bluez/hci0/dev_AA_BB_CC_DD_EE_FF")
	bluezUniq = ":1.7"
	alsaUniq  = ":1.9"
)

// senderOf is the daemon that sends a signal of path: BlueALSA for its
// objects, bluetoothd for every other one.
func senderOf(path dbus.ObjectPath) string {
	if path == alsaRoot || strings.HasPrefix(string(path), string(alsaRoot)+"/") {
		return alsaUniq
	}
	return bluezUniq
}

// objectRoot is the path of the ObjectManager signals about path.
func objectRoot(path dbus.ObjectPath) dbus.ObjectPath {
	if senderOf(path) == alsaUniq {
		return alsaRoot
	}
	return bluezRoot
}

// nameOwnerChanged is the bus daemon's signal of a new owner of name.
func nameOwnerChanged(name, old, owner string) *dbus.Signal {
	return &dbus.Signal{Sender: busName, Path: busPath, Name: sigNameOwner, Body: []any{name, old, owner}}
}

// recorded is one line of transcript.jsonl.
type recorded struct {
	T     int64             `json:"t"`
	Step  string            `json:"step"`
	Kind  string            `json:"kind"`
	Name  string            `json:"name"`
	Path  string            `json:"path"`
	Args  []json.RawMessage `json:"args"`
	Reply []json.RawMessage `json:"reply"`
	Err   string            `json:"err"`
}

var (
	transcriptOnce sync.Once
	transcript     []recorded
	transcriptErr  error
)

// loadTranscript reads the recording, with the redacted addresses replaced
// by fixed ones so object paths are valid again.
func loadTranscript(t *testing.T) []recorded {
	t.Helper()
	transcriptOnce.Do(func() {
		f, err := os.Open("testdata/contact/transcript.jsonl")
		if err != nil {
			transcriptErr = err
			return
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for sc.Scan() {
			line := sc.Text()
			// The recorder escapes < and > as JSON unicode escapes.
			esc := strings.NewReplacer("<", `\`+"u003c", ">", `\`+"u003e").Replace
			line = strings.ReplaceAll(line, esc("dev_<peer-addr>"), "dev_11_22_33_44_55_66")
			line = strings.ReplaceAll(line, esc("<peer-addr>"), peerAddr)
			line = strings.ReplaceAll(line, esc("<node-addr>"), "DC:A6:32:00:00:01")
			var r recorded
			if err := json.Unmarshal([]byte(line), &r); err != nil {
				transcriptErr = err
				return
			}
			transcript = append(transcript, r)
		}
		transcriptErr = sc.Err()
	})
	if transcriptErr != nil {
		t.Fatalf("transcript: %v", transcriptErr)
	}
	return transcript
}

// stepEvents returns the recorded signals and agent calls of the given steps.
func stepEvents(t *testing.T, steps ...string) []recorded {
	t.Helper()
	var out []recorded
	for _, r := range loadTranscript(t) {
		if r.Kind != "signal" && r.Kind != "agent" {
			continue
		}
		for _, s := range steps {
			if r.Step == s {
				out = append(out, r)
			}
		}
	}
	if len(out) == 0 {
		t.Fatalf("no recorded events in steps %v", steps)
	}
	return out
}

// recordedReply returns the reply of the first recorded call of method at
// path.
func recordedReply(t *testing.T, method, path string) []json.RawMessage {
	t.Helper()
	for _, r := range loadTranscript(t) {
		if r.Kind == "call" && r.Name == method && r.Path == path {
			return r.Reply
		}
	}
	t.Fatalf("no recorded call %s %s", method, path)
	return nil
}

// variant decodes a recorded {"sig": ..., "v": ...} value.
func variant(t *testing.T, raw json.RawMessage) dbus.Variant {
	t.Helper()
	var sv struct {
		Sig string          `json:"sig"`
		V   json.RawMessage `json:"v"`
	}
	if err := json.Unmarshal(raw, &sv); err != nil {
		t.Fatalf("variant %s: %v", raw, err)
	}
	return dbus.MakeVariant(value(t, sv.Sig, sv.V))
}

func value(t *testing.T, sig string, raw json.RawMessage) any {
	t.Helper()
	must := func(err error) {
		if err != nil {
			t.Fatalf("value %s %s: %v", sig, raw, err)
		}
	}
	switch sig {
	case "s", "o":
		var s string
		must(json.Unmarshal(raw, &s))
		if sig == "o" {
			return dbus.ObjectPath(s)
		}
		return s
	case "b":
		var b bool
		must(json.Unmarshal(raw, &b))
		return b
	case "y":
		var n uint8
		must(json.Unmarshal(raw, &n))
		return n
	case "q":
		var n uint16
		must(json.Unmarshal(raw, &n))
		return n
	case "n":
		var n int16
		must(json.Unmarshal(raw, &n))
		return n
	case "u":
		var n uint32
		must(json.Unmarshal(raw, &n))
		return n
	case "as":
		var l []string
		must(json.Unmarshal(raw, &l))
		if l == nil {
			l = []string{}
		}
		return l
	case "ay":
		var s string
		must(json.Unmarshal(raw, &s))
		b, err := hex.DecodeString(s)
		must(err)
		return b
	case "a{sv}":
		return props(t, raw)
	}
	t.Fatalf("value: signature %q not known to the fake", sig)
	return nil
}

func props(t *testing.T, raw json.RawMessage) map[string]dbus.Variant {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("props %s: %v", raw, err)
	}
	out := map[string]dbus.Variant{}
	for k, v := range m {
		out[k] = variant(t, v)
	}
	return out
}

func ifaces(t *testing.T, raw json.RawMessage) map[string]map[string]dbus.Variant {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("ifaces %s: %v", raw, err)
	}
	out := map[string]map[string]dbus.Variant{}
	for k, v := range m {
		out[k] = props(t, v)
	}
	return out
}

// managed decodes a recorded GetManagedObjects reply.
func managed(t *testing.T, raw json.RawMessage) map[dbus.ObjectPath]map[string]map[string]dbus.Variant {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("managed: %v", err)
	}
	out := map[dbus.ObjectPath]map[string]map[string]dbus.Variant{}
	for k, v := range m {
		out[dbus.ObjectPath(k)] = ifaces(t, v)
	}
	return out
}

// toSignal turns a recorded signal into the godbus signal.
func toSignal(t *testing.T, r recorded) *dbus.Signal {
	t.Helper()
	s := &dbus.Signal{Sender: senderOf(dbus.ObjectPath(r.Path)), Path: dbus.ObjectPath(r.Path), Name: r.Name}
	str := func(raw json.RawMessage) string {
		var v string
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatalf("signal %s: %v", r.Name, err)
		}
		return v
	}
	strs := func(raw json.RawMessage) []string {
		var v []string
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatalf("signal %s: %v", r.Name, err)
		}
		return v
	}
	switch r.Name {
	case sigPropsChanged:
		s.Body = []any{str(r.Args[0]), props(t, r.Args[1]), strs(r.Args[2])}
	case sigIfacesAdded:
		s.Body = []any{dbus.ObjectPath(str(r.Args[0])), ifaces(t, r.Args[1])}
	case sigIfacesRemove:
		s.Body = []any{dbus.ObjectPath(str(r.Args[0])), strs(r.Args[1])}
	default:
		t.Fatalf("signal %s not known to the fake", r.Name)
	}
	return s
}

// connectResult is what one connect of the phone's audio does in the fake: it blocks
// for Delay (or until the caller's context ends), then emits Then and
// fails with Err when set.
type connectResult struct {
	Delay time.Duration
	Err   string
	Then  []*dbus.Signal
}

// fakeBus is BlueZ and BlueALSA on a system bus, offline.
type fakeBus struct {
	t *testing.T

	mu       sync.Mutex
	objs     objects
	sigs     chan *dbus.Signal
	subs     int
	exported map[dbus.ObjectPath]any
	calls    []string
	rf       *fakeRfkill
	// busyAfterUnblock is how many Powered=true calls answer Busy after
	// the unblock (the controller was still coming up, step a).
	busyAfterUnblock int
	// silentAlias drops the Alias change signal.
	silentAlias bool
	connects    []connectResult
	// fail maps "method path" or "method" to an error name for every call.
	fail map[string]string
	open func(path dbus.ObjectPath) ([]any, error)
	// owners answers GetNameOwner; a missing name has no owner.
	owners map[string]string
	// onUnregister runs at UnregisterAgent, without the fake's lock.
	onUnregister func()
	// player answers a MediaPlayer1 command, without the fake's lock.
	player func(ctx context.Context, member string) error
	// profile answers Device1.DisconnectProfile and ConnectProfile of uuid,
	// without the fake's lock.
	profile func(ctx context.Context, member, uuid string) error
}

// newFakeBus returns BlueZ as the contact test found it at the start
// (step a GetManagedObjects), with BlueALSA empty.
func newFakeBus(t *testing.T) *fakeBus {
	t.Helper()
	f := &fakeBus{
		t: t, objs: objects{}, sigs: make(chan *dbus.Signal, 1024),
		exported: map[dbus.ObjectPath]any{}, rf: &fakeRfkill{blocked: true},
		busyAfterUnblock: 2, fail: map[string]string{},
		owners: map[string]string{bluezName: bluezUniq, alsaName: alsaUniq},
	}
	reply := recordedReply(t, objMgrIface+".GetManagedObjects", "/")
	for path, ifs := range managed(t, reply[0]) {
		for iface, p := range ifs {
			f.objs.store(path, iface, p)
		}
	}
	return f
}

// emit applies a signal to the fake's objects and delivers it.
func (f *fakeBus) emit(sigs ...*dbus.Signal) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.emitLocked(sigs...)
}

func (f *fakeBus) emitLocked(sigs ...*dbus.Signal) {
	for _, s := range sigs {
		f.objs.apply(s)
		if f.subs > 0 {
			f.sigs <- s
		}
	}
}

func propsChanged(path dbus.ObjectPath, iface string, kv ...any) *dbus.Signal {
	m := map[string]dbus.Variant{}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i].(string)] = dbus.MakeVariant(kv[i+1])
	}
	return &dbus.Signal{Sender: senderOf(path), Path: path, Name: sigPropsChanged, Body: []any{iface, m, []string{}}}
}

func ifacesAdded(path dbus.ObjectPath, iface string, p map[string]dbus.Variant) *dbus.Signal {
	return &dbus.Signal{Sender: senderOf(path), Path: objectRoot(path), Name: sigIfacesAdded,
		Body: []any{path, map[string]map[string]dbus.Variant{iface: p}}}
}

func ifacesRemoved(path dbus.ObjectPath, names ...string) *dbus.Signal {
	return &dbus.Signal{Sender: senderOf(path), Path: objectRoot(path), Name: sigIfacesRemove, Body: []any{path, names}}
}

// addDevice adds a device the way BlueZ announced the laptop (step d).
func (f *fakeBus) addDevice(path dbus.ObjectPath, paired bool) {
	f.emit(ifacesAdded(path, deviceIface, map[string]dbus.Variant{
		"Adapter":   dbus.MakeVariant(DefaultAdapter),
		"Connected": dbus.MakeVariant(true),
		"Paired":    dbus.MakeVariant(paired),
		"Bonded":    dbus.MakeVariant(paired),
		"Trusted":   dbus.MakeVariant(false),
	}))
}

func (f *fakeBus) Subscribe() (<-chan *dbus.Signal, func(), error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.subs++
	var once sync.Once
	return f.sigs, func() {
		once.Do(func() {
			f.mu.Lock()
			f.subs--
			f.mu.Unlock()
		})
	}, nil
}

func (f *fakeBus) Export(v any, path dbus.ObjectPath, iface string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if iface != agentIface {
		return fmt.Errorf("unexpected export of %s", iface)
	}
	if v == nil {
		delete(f.exported, path)
	} else {
		f.exported[path] = v
	}
	return nil
}

// agent returns the exported agent object, as BlueZ would call it.
func (f *fakeBus) agent() *agent {
	f.t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	a, ok := f.exported[DefaultAgentPath].(*agent)
	if !ok {
		f.t.Fatal("no agent exported")
	}
	return a
}

func (f *fakeBus) called(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func (f *fakeBus) adapterBool(name string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.objs.boolProp(DefaultAdapter, adapterIface, name)
}

// connectAudio is how the fake names ConnectProfile of the phone's audio.
const connectAudio = deviceIface + ".ConnectProfile(audio)"

func dbusErr(name string) error { return dbus.Error{Name: name, Body: []any{name}} }

func (f *fakeBus) Call(ctx context.Context, dest string, path dbus.ObjectPath, method string, args ...any) ([]any, error) {
	f.mu.Lock()
	if method == deviceIface+".ConnectProfile" && len(args) == 1 && args[0] == a2dpSource {
		method = connectAudio
	}
	entry := method + " " + string(path)
	if method == propsIface+".Set" && len(args) == 3 {
		entry = fmt.Sprintf("%s %v=%v", method, args[1], args[2].(dbus.Variant).Value())
	}
	f.calls = append(f.calls, entry)
	if name, ok := f.fail[entry]; ok && entry != method+" "+string(path) {
		f.mu.Unlock()
		return nil, dbusErr(name)
	}
	if name, ok := f.fail[method+" "+string(path)]; ok {
		f.mu.Unlock()
		return nil, dbusErr(name)
	}
	if name, ok := f.fail[method]; ok {
		f.mu.Unlock()
		return nil, dbusErr(name)
	}
	switch method {
	case busName + ".GetNameOwner":
		defer f.mu.Unlock()
		name, _ := args[0].(string)
		if owner, ok := f.owners[name]; ok {
			return []any{owner}, nil
		}
		return nil, dbusErr("org.freedesktop.DBus.Error.NameHasNoOwner")
	case objMgrIface + ".GetManagedObjects":
		defer f.mu.Unlock()
		// A copy, as a reply off the wire is: the fake goes on changing
		// its own objects.
		out := map[dbus.ObjectPath]map[string]map[string]dbus.Variant{}
		for p, ifs := range f.objs {
			if (dest == alsaName) == strings.HasPrefix(string(p), string(alsaRoot)) {
				out[p] = map[string]map[string]dbus.Variant{}
				for iface, props := range ifs {
					out[p][iface] = map[string]dbus.Variant{}
					for k, v := range props {
						out[p][iface][k] = v
					}
				}
			}
		}
		return []any{out}, nil
	case propsIface + ".Set":
		defer f.mu.Unlock()
		return nil, f.setLocked(path, args)
	case agentMgrIface + ".RegisterAgent", agentMgrIface + ".RequestDefaultAgent":
		f.mu.Unlock()
		return nil, nil
	case agentMgrIface + ".UnregisterAgent":
		hook := f.onUnregister
		f.mu.Unlock()
		if hook != nil {
			hook()
		}
		return nil, nil
	case adapterIface + ".RemoveDevice":
		defer f.mu.Unlock()
		dev, _ := args[0].(dbus.ObjectPath)
		if !f.objs.boolProp(DefaultAdapter, adapterIface, "Powered") {
			return nil, dbusErr("org.bluez.Error.NotReady") // from BlueZ's source, not recorded
		}
		if !f.objs.has(dev, deviceIface) {
			return nil, dbusErr(errDoesNotExist)
		}
		for p := range f.objs {
			if p == dev || strings.HasPrefix(string(p), string(dev)+"/") {
				var names []string
				for n := range f.objs[p] {
					names = append(names, n)
				}
				f.emitLocked(ifacesRemoved(p, names...))
			}
		}
		return nil, nil
	case deviceIface + ".Disconnect":
		defer f.mu.Unlock()
		if !f.objs.boolProp(path, deviceIface, "Connected") {
			return nil, dbusErr(errNotConnected)
		}
		if tr := f.objs.transportOf(path); tr != "" {
			f.emitLocked(ifacesRemoved(tr, transportIface))
		}
		f.emitLocked(propsChanged(path, deviceIface, "Connected", false))
		return nil, nil
	case connectAudio:
		if len(f.connects) == 0 {
			f.mu.Unlock()
			return nil, dbusErr("org.bluez.Error.Failed")
		}
		res := f.connects[0]
		f.connects = f.connects[1:]
		f.mu.Unlock()
		select {
		case <-time.After(res.Delay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		f.emit(res.Then...)
		if res.Err != "" {
			return nil, dbusErr(res.Err)
		}
		return nil, nil
	case mediaPlayerIface + ".Pause", mediaPlayerIface + ".Play", mediaPlayerIface + ".Next", mediaPlayerIface + ".Previous":
		player := f.player
		f.mu.Unlock()
		if player == nil {
			return nil, nil
		}
		return nil, player(ctx, strings.TrimPrefix(method, mediaPlayerIface+"."))
	case deviceIface + ".DisconnectProfile", deviceIface + ".ConnectProfile":
		profile := f.profile
		f.mu.Unlock()
		if profile == nil {
			return nil, nil
		}
		uuid, _ := args[0].(string)
		return nil, profile(ctx, strings.TrimPrefix(method, deviceIface+"."), uuid)
	case pcmIface + ".Open":
		open := f.open
		f.mu.Unlock()
		if open == nil {
			return nil, dbusErr("org.bluealsa.Error.Failed")
		}
		return open(path)
	}
	f.mu.Unlock()
	return nil, fmt.Errorf("fake: unexpected call %s on %s", method, path)
}

// setLocked is Properties.Set on the adapter: Powered as recorded in step
// a, every other property echoed by its change signal.
func (f *fakeBus) setLocked(path dbus.ObjectPath, args []any) error {
	iface, _ := args[0].(string)
	name, _ := args[1].(string)
	v, _ := args[2].(dbus.Variant)
	if path != DefaultAdapter || iface != adapterIface {
		return fmt.Errorf("fake: Set on %s %s", path, iface)
	}
	if name == "Powered" && v.Value() == true {
		if f.rf.isBlocked() {
			// adapter.json powered_while_blocked_error
			return dbusErr("org.bluez.Error.Failed")
		}
		if f.busyAfterUnblock > 0 {
			f.busyAfterUnblock--
			return dbusErr("org.bluez.Error.Busy")
		}
	}
	if name == "Alias" && f.silentAlias {
		f.objs.store(path, iface, map[string]dbus.Variant{name: v})
		return nil
	}
	if f.objs.has(path, iface) {
		if old, ok := f.objs[path][iface][name]; ok && old.Value() == v.Value() {
			return nil // BlueZ signals changes only
		}
	}
	f.emitLocked(&dbus.Signal{Sender: bluezUniq, Path: path, Name: sigPropsChanged,
		Body: []any{iface, map[string]dbus.Variant{name: v}, []string{}}})
	return nil
}

// fakeRfkill is the soft block of the controller.
type fakeRfkill struct {
	mu       sync.Mutex
	blocked  bool
	stuck    bool // Unblock fails (no descriptor)
	blocks   int
	unblocks int
}

func (r *fakeRfkill) isBlocked() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.blocked
}

func (r *fakeRfkill) Block(context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.blocks++
	r.blocked = true
	return nil
}

func (r *fakeRfkill) Unblock(context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.unblocks++
	if r.stuck {
		return ErrNoRfkill
	}
	r.blocked = false
	return nil
}

// fastTiming keeps the tests short; the bounds that a test exercises are
// set by the test itself.
func fastTiming() Timing {
	return Timing{
		CallTimeout: 2 * time.Second, PowerRetry: time.Second, PowerPause: 5 * time.Millisecond,
		PropertyWait: time.Second, AttemptLimit: 10 * time.Second, PairBound: 10 * time.Second,
		ConnectBound: 2 * time.Second, PagePause: 10 * time.Millisecond,
	}
}

// started returns a controller started on f and its events, without the
// PlaybackChanged ones; those are startedWith's (playback_test.go).
func started(t *testing.T, f *fakeBus, tm Timing) (*Controller, <-chan Event) {
	t.Helper()
	c, all := startedWith(t, f, Options{Timing: tm})
	out := make(chan Event)
	quit := make(chan struct{})
	t.Cleanup(func() { close(quit) })
	go func() {
		defer close(out)
		for e := range all {
			if e.Kind == PlaybackChanged {
				continue
			}
			select {
			case out <- e:
			case <-quit:
				return
			}
		}
	}()
	return c, out
}

// startedWith returns a controller started on f and all its events.
func startedWith(t *testing.T, f *fakeBus, opts Options) (*Controller, <-chan Event) {
	t.Helper()
	c := New(f, f.rf, opts)
	ev, err := c.Start(context.Background(), Config{DeviceName: "Living room"})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = c.Stop() })
	return c, ev
}

const eventWait = 5 * time.Second

func nextEvent(t *testing.T, ch <-chan Event) Event {
	t.Helper()
	select {
	case e, ok := <-ch:
		if !ok {
			t.Fatal("events closed")
		}
		return e
	case <-time.After(eventWait):
		t.Fatal("no event")
	}
	return Event{}
}

func expectEvent(t *testing.T, ch <-chan Event, kind EventKind) Event {
	t.Helper()
	e := nextEvent(t, ch)
	if e.Kind != kind {
		t.Fatalf("event %v (%v), want %v", e.Kind, e.Outcome, kind)
	}
	return e
}

func expectNoEvent(t *testing.T, ch <-chan Event, d time.Duration) {
	t.Helper()
	select {
	case e := <-ch:
		t.Fatalf("unexpected event %v (%v)", e.Kind, e.Outcome)
	case <-time.After(d):
	}
}

// waitFor polls a condition of a fake for at most eventWait.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	end := time.Now().Add(eventWait)
	for !cond() {
		if time.Now().After(end) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

// confirm runs RequestConfirmation as BlueZ does, in its own goroutine,
// and returns its result channel.
func confirm(f *fakeBus, dev dbus.ObjectPath, passkey uint32) <-chan *dbus.Error {
	res := make(chan *dbus.Error, 1)
	g := f.agent()
	go func() { res <- g.RequestConfirmation(bluezUniq, dev, passkey) }()
	return res
}

func result(t *testing.T, ch <-chan *dbus.Error) *dbus.Error {
	t.Helper()
	select {
	case e := <-ch:
		return e
	case <-time.After(eventWait):
		t.Fatal("agent call did not return")
	}
	return nil
}

// replay delivers recorded signals in order; agent calls are handed to
// onAgent (nil: skipped).
func replay(t *testing.T, f *fakeBus, evs []recorded, onAgent func(r recorded)) {
	t.Helper()
	for _, r := range evs {
		switch r.Kind {
		case "signal":
			f.emit(toSignal(t, r))
		case "agent":
			if onAgent != nil {
				onAgent(r)
			}
		}
	}
}

// until returns the events before the first one that matches, and the rest.
func until(evs []recorded, match func(r recorded) bool) (before, rest []recorded) {
	for i, r := range evs {
		if match(r) {
			return evs[:i], evs[i:]
		}
	}
	return evs, nil
}
