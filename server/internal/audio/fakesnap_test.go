package audio

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
)

// fakeSnap is a stateful snapserver 0.31.0 for the manager's tests. Its
// answers follow the shapes recorded against the real snapserver 0.31.0.
type fakeSnap struct {
	mu      sync.Mutex
	version string
	down    bool
	streams []string // lobby first
	groups  []*fakeGroup
	calls   []string // "Method arg1 arg2", in order, mutations only
	// conns counts the requests per client connection (remote address).
	conns map[string]int
	// dropAnswer: so many next calls of a method are executed, then the
	// connection closes without an answer.
	dropAnswer map[string]int
	// refuse: methods answered with an error without being executed.
	refuse map[string]bool
}

type fakeGroup struct {
	id      string
	stream  string
	clients []*fakeClient
}

type fakeClient struct {
	id        string
	connected bool
	percent   int
	muted     bool
}

func newFakeSnap(t *testing.T) (*fakeSnap, *Client) {
	t.Helper()
	f := &fakeSnap{version: "0.31.0", streams: []string{LobbyStream}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, &Client{BaseURL: srv.URL, HTTP: srv.Client()}
}

// connect connects a snapclient: a new client gets its own group on the first
// stream, as snapserver does; a known one is marked connected again.
func (f *fakeSnap) connect(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, c := f.find(id); c != nil {
		c.connected = true
		return
	}
	f.groups = append(f.groups, &fakeGroup{id: "g-" + id, stream: f.streams[0], clients: []*fakeClient{{id: id, connected: true, percent: 100}}})
}

func (f *fakeSnap) disconnect(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, c := f.find(id); c != nil {
		c.connected = false
	}
}

// clientSetsVolume changes a client's stored volume as the client itself (or a
// host with its ID) could, without a call of the manager.
func (f *fakeSnap) clientSetsVolume(id string, percent int, muted bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, c := f.find(id); c != nil {
		c.percent, c.muted = percent, muted
	}
}

// joinGroup connects a new client into the group of an existing one, as a
// Group.SetClients of someone else would.
func (f *fakeSnap) joinGroup(id, of string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	g, _ := f.find(of)
	g.clients = append(g.clients, &fakeClient{id: id, connected: true, percent: 100})
}

// restart loses every stream but lobby and every client.
func (f *fakeSnap) restart() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.streams = []string{LobbyStream}
	f.groups = nil
}

func (f *fakeSnap) addStreamDirect(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.streams = append(f.streams, name)
}

func (f *fakeSnap) groupStream(clientID string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	g, _ := f.find(clientID)
	if g == nil {
		return ""
	}
	return g.stream
}

func (f *fakeSnap) hasClient(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, c := f.find(id)
	return c != nil
}

func (f *fakeSnap) volume(id string) (int, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, c := f.find(id)
	if c == nil {
		return -1, false
	}
	return c.percent, c.muted
}

func (f *fakeSnap) hasStream(name string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Contains(f.streams, name)
}

func (f *fakeSnap) takeCalls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.calls
	f.calls = nil
	return c
}

func (f *fakeSnap) find(id string) (*fakeGroup, *fakeClient) {
	for _, g := range f.groups {
		for _, c := range g.clients {
			if c.id == id {
				return g, c
			}
		}
	}
	return nil, nil
}

func (f *fakeSnap) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID     int64          `json:"id"`
		Method string         `json:"method"`
		Params map[string]any `json:"params"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	if f.down {
		f.mu.Unlock()
		http.Error(w, "down", http.StatusServiceUnavailable)
		return
	}
	result, errData := f.handle(req.Method, req.Params)
	// As snapserver 0.31.0: a later request on a kept-alive connection is
	// executed but answered with an empty 200.
	if f.conns == nil {
		f.conns = map[string]int{}
	}
	f.conns[r.RemoteAddr]++
	reused := f.conns[r.RemoteAddr] > 1
	drop := f.dropAnswer[req.Method] > 0
	if drop {
		f.dropAnswer[req.Method]--
	}
	f.mu.Unlock()
	if reused {
		w.Header().Set("Content-Length", "0")
		w.WriteHeader(http.StatusOK)
		return
	}
	if drop {
		// Executed, then the connection closes without an answer.
		if hj, ok := w.(http.Hijacker); ok {
			if conn, _, err := hj.Hijack(); err == nil {
				_ = conn.Close()
				return
			}
		}
	}
	resp := map[string]any{"jsonrpc": "2.0", "id": req.ID}
	if errData != "" {
		resp["error"] = map[string]any{"code": -32603, "message": "Internal error", "data": errData}
	} else {
		resp["result"] = result
	}
	_ = json.NewEncoder(w).Encode(resp)
}

func (f *fakeSnap) handle(method string, p map[string]any) (any, string) {
	str := func(k string) string { s, _ := p[k].(string); return s }
	if f.refuse[method] {
		return nil, "refused"
	}
	switch method {
	case "Server.GetRPCVersion":
		return map[string]any{"major": 23, "minor": 0, "patch": 0}, ""
	case "Server.GetStatus":
		return map[string]any{"server": f.status()}, ""
	case "Stream.AddStream":
		u, err := url.Parse(str("streamUri"))
		if err != nil {
			return nil, err.Error()
		}
		name := u.Query().Get("name")
		f.calls = append(f.calls, "Stream.AddStream "+name)
		if slices.Contains(f.streams, name) {
			return nil, fmt.Sprintf("Stream with name %q already exists", name)
		}
		f.streams = append(f.streams, name)
		return map[string]any{"id": name}, ""
	case "Stream.RemoveStream":
		id := str("id")
		f.calls = append(f.calls, "Stream.RemoveStream "+id)
		f.streams = slices.DeleteFunc(f.streams, func(s string) bool { return s == id })
		return map[string]any{"id": id}, "" // 0.31.0 answers success for an unknown id too
	case "Group.SetStream":
		id, sid := str("id"), str("stream_id")
		f.calls = append(f.calls, "Group.SetStream "+id+" "+sid)
		i := slices.IndexFunc(f.groups, func(g *fakeGroup) bool { return g.id == id })
		if i < 0 {
			return nil, "Group not found"
		}
		if !slices.Contains(f.streams, sid) {
			return nil, "Stream not found"
		}
		f.groups[i].stream = sid
		return map[string]any{"stream_id": sid}, ""
	case "Group.SetClients":
		// As snapserver 0.31.0: a client taken out gets a new group of its own
		// on the group's stream, a client added leaves its group, an empty
		// group is dropped.
		id := str("id")
		raw, _ := p["clients"].([]any)
		var ids []string
		for _, r := range raw {
			s, _ := r.(string)
			ids = append(ids, s)
		}
		f.calls = append(f.calls, "Group.SetClients "+id+" "+strings.Join(ids, ","))
		i := slices.IndexFunc(f.groups, func(g *fakeGroup) bool { return g.id == id })
		if i < 0 {
			return nil, "Group not found"
		}
		g := f.groups[i]
		var keep []*fakeClient
		for _, c := range g.clients {
			if slices.Contains(ids, c.id) {
				keep = append(keep, c)
				continue
			}
			f.groups = append(f.groups, &fakeGroup{id: "g-new-" + c.id, stream: g.stream, clients: []*fakeClient{c}})
		}
		for _, cid := range ids {
			og, c := f.find(cid)
			if c == nil || og == g {
				continue
			}
			og.clients = slices.DeleteFunc(og.clients, func(x *fakeClient) bool { return x == c })
			keep = append(keep, c)
		}
		g.clients = keep
		f.groups = slices.DeleteFunc(f.groups, func(x *fakeGroup) bool { return len(x.clients) == 0 })
		return map[string]any{"server": f.status()}, ""
	case "Client.SetVolume":
		id := str("id")
		v, _ := p["volume"].(map[string]any)
		pct, _ := v["percent"].(float64)
		muted, _ := v["muted"].(bool)
		f.calls = append(f.calls, fmt.Sprintf("Client.SetVolume %s %d %t", id, int(pct), muted))
		_, c := f.find(id)
		if c == nil {
			return nil, "Client not found"
		}
		c.percent, c.muted = int(pct), muted
		return map[string]any{"volume": map[string]any{"percent": c.percent, "muted": c.muted}}, ""
	case "Server.DeleteClient":
		id := str("id")
		f.calls = append(f.calls, "Server.DeleteClient "+id)
		g, _ := f.find(id)
		if g == nil {
			return nil, "Client not found"
		}
		g.clients = slices.DeleteFunc(g.clients, func(c *fakeClient) bool { return c.id == id })
		if len(g.clients) == 0 {
			f.groups = slices.DeleteFunc(f.groups, func(x *fakeGroup) bool { return x == g })
		}
		return map[string]any{"server": f.status()}, ""
	}
	return nil, "Method not found"
}

func (f *fakeSnap) status() map[string]any {
	groups := []any{}
	for _, g := range f.groups {
		clients := []any{}
		for _, c := range g.clients {
			clients = append(clients, map[string]any{
				"id": c.id, "connected": c.connected,
				"config":     map[string]any{"volume": map[string]any{"percent": c.percent, "muted": c.muted}},
				"host":       map[string]any{"name": "pi", "ip": "10.0.0.2"},
				"snapclient": map[string]any{"version": "0.31.0"},
			})
		}
		groups = append(groups, map[string]any{"id": g.id, "stream_id": g.stream, "clients": clients})
	}
	streams := []any{}
	for _, s := range f.streams {
		streams = append(streams, map[string]any{"id": s, "status": "idle", "uri": map[string]any{"raw": "pipe:///x/" + s}})
	}
	return map[string]any{
		"server":  map[string]any{"snapserver": map[string]any{"version": f.version}},
		"groups":  groups,
		"streams": streams,
	}
}
