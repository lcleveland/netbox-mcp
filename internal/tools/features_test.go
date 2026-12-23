package tools

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lcleveland/netbox-mcp/internal/config"
	"github.com/lcleveland/netbox-mcp/internal/netbox"
)

// fakeNetBox answers /api/status/ with version and records every other
// request as "METHOD path?query".
type fakeNetBox struct {
	mu      sync.Mutex
	version string
	reqs    []string
	status  int
}

func (f *fakeNetBox) handler(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.URL.Path == "/api/status/" {
		f.reqs = append(f.reqs, "status")
		fmt.Fprintf(w, `{"netbox-version":%q}`, f.version)
		return
	}
	f.reqs = append(f.reqs, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
	if f.status != 0 && r.Method != http.MethodGet {
		w.WriteHeader(f.status)
		if f.status == http.StatusAccepted {
			fmt.Fprint(w, `{"job":{"id":42,"url":"x","status":"pending"}}`)
			return
		}
	}
	if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "s/") {
		fmt.Fprint(w, `{"count":0,"results":[]}`)
		return
	}
	fmt.Fprint(w, `{"id":1}`)
}

func (f *fakeNetBox) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.reqs...)
}

func (f *fakeNetBox) writes() int {
	n := 0
	for _, r := range f.requests() {
		if r != "status" && !strings.HasPrefix(r, "GET ") {
			n++
		}
	}
	return n
}

// featureSession is a server with every verb on, over a fake NetBox of
// version, limited to protocol versions (nil: all), with client opts.
func featureSession(t *testing.T, version string, versions []string, opts *mcp.ClientOptions) (*mcp.ClientSession, *fakeNetBox) {
	t.Helper()
	f := &fakeNetBox{version: version}
	srv := httptest.NewServer(http.HandlerFunc(f.handler))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	c := netbox.New(u, "nbt_k.secretsecret", srv.Client())
	c.Attempts = 1
	cfg := &config.Config{URL: u, MaxBulk: 50, AllowCreate: true, AllowUpdate: true, AllowDelete: true}
	s := mcp.NewServer(&mcp.Implementation{Name: "test"}, &mcp.ServerOptions{SupportedProtocolVersions: versions})
	Register(s, Deps{Client: c, Config: cfg})
	st, ct := mcp.NewInMemoryTransports()
	ctx := context.Background()
	if _, err := s.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "client"}, opts).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs, f
}

// 4.8-only endpoints, filters, body fields and params are refused on 4.7
// before NetBox is asked (it would ignore them and answer as if they
// applied), and pass through on 4.8. The version is read once.
func TestVersionGate(t *testing.T) {
	cases := []struct {
		tool string
		args map[string]any
		sent string // the request 4.8 gets
	}{
		{"netbox_prefix", map[string]any{"action": "list", "query": map[string]any{"classification": "private"}}, "classification=private"},
		{"netbox_prefix", map[string]any{"action": "list", "query": map[string]any{"classification__n": "public"}}, "classification__n=public"},
		{"netbox_interface_write", map[string]any{"action": "update", "id": 3, "reason": "r", "body": map[string]any{"lag_mode": "active"}}, "PATCH /api/dcim/interfaces/3/"},
		{"netbox_mac_block", map[string]any{"action": "list"}, "GET /api/dcim/mac-blocks/"},
		{"netbox_device", map[string]any{"action": "get", "id": 7, "include": "interfaces.ip_addresses", "omit": "interfaces.device"},
			"include=interfaces.ip_addresses&omit=config_context%2Cinterfaces.device"},
		{"netbox_available", map[string]any{"action": "list", "kind": "mac", "parent_id": 2}, "GET /api/dcim/mac-blocks/2/available-mac-addresses/"},
	}
	for _, c := range cases {
		cs, f := featureSession(t, "4.7.6", nil, nil)
		if _, isErr, text := call(t, cs, c.tool, c.args); !isErr || !strings.Contains(text, "needs NetBox 4.8") {
			t.Errorf("4.7 %s %v: isErr %v %q", c.tool, c.args, isErr, text)
		}
		if r := f.requests(); len(r) != 1 || r[0] != "status" {
			t.Errorf("4.7 %s: sent %v", c.tool, r)
		}
		cs, f = featureSession(t, "4.8.0", nil, nil)
		if _, isErr, text := call(t, cs, c.tool, c.args); isErr {
			t.Errorf("4.8 %s: %s", c.tool, text)
		}
		r := f.requests()
		if len(r) != 2 || !strings.Contains(r[1], c.sent) {
			t.Errorf("4.8 %s: sent %v, want %q", c.tool, r, c.sent)
		}
	}
	// A 4.7 call with no newer keys asks nothing; the version is cached.
	cs, f := featureSession(t, "4.8.0", nil, nil)
	call(t, cs, "netbox_device", map[string]any{"action": "list"})
	call(t, cs, "netbox_mac_block", map[string]any{"action": "list"})
	call(t, cs, "netbox_mac_block", map[string]any{"action": "list"})
	if r := f.requests(); r[0] == "status" || strings.Count(strings.Join(r, " "), "status") != 1 {
		t.Errorf("version not cached or asked needlessly: %v", r)
	}
}

func TestBackgroundBulk(t *testing.T) {
	cs, f := featureSession(t, "4.7.6", nil, nil)
	if _, isErr, _ := call(t, cs, "netbox_site_write", map[string]any{"action": "update", "id": 1, "reason": "r", "background": true, "body": map[string]any{"name": "x"}}); !isErr {
		t.Error("background on a single write accepted")
	}
	f.status = http.StatusAccepted
	out, isErr, text := call(t, cs, "netbox_site_write", map[string]any{"action": "update", "reason": "r", "background": true,
		"body": []any{map[string]any{"id": 1, "name": "x"}}})
	if isErr || out["status"] != float64(202) || !strings.Contains(fmt.Sprint(out["note"]), "netbox_job get id 42") {
		t.Fatalf("background: %v %s", out, text)
	}
	if r := f.requests(); r[len(r)-1] != "PATCH /api/dcim/sites/?background=true" {
		t.Errorf("sent %v", r)
	}
}

// A client that supports elicitation is asked before a delete or a bulk
// write, over the current protocol (MRTR, the SDK client answering and
// retrying itself) and over 2025-11-25 (an elicitation request): declined,
// nothing is sent; accepted, it goes ahead. Single creates and updates are
// not asked about.
func TestDestructiveWriteConfirmed(t *testing.T) {
	calls := []struct {
		tool string
		args map[string]any
		want string
	}{
		{"netbox_site_write", map[string]any{"action": "delete", "id": 5, "reason": "gone"}, "netbox_site_write delete on id 5"},
		{"netbox_site_write", map[string]any{"action": "update", "reason": "gone", "body": []any{map[string]any{"id": 5, "status": "retired"}}}, "netbox_site_write update on 1 objects (ids 5)"},
		{"netbox_api_write", map[string]any{"method": "DELETE", "path": "/api/dcim/sites/5/", "reason": "gone"}, "netbox_api_write delete on /api/dcim/sites/5/"},
		{"netbox_available_write", map[string]any{"action": "allocate", "kind": "ip", "parent_id": 2, "reason": "gone", "body": []any{map[string]any{}, map[string]any{}}}, "netbox_available_write allocate on ip in parent 2, 2 objects"},
	}
	for _, versions := range [][]string{nil, {"2025-11-25"}} {
		for _, accept := range []bool{false, true} {
			for _, c := range calls {
				var asked []string
				cs, f := featureSession(t, "4.7.6", versions, &mcp.ClientOptions{
					ElicitationHandler: func(_ context.Context, r *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
						asked = append(asked, r.Params.Message)
						return &mcp.ElicitResult{Action: map[bool]string{true: "accept", false: "decline"}[accept]}, nil
					}})
				call(t, cs, "netbox_site_write", map[string]any{"action": "create", "reason": "r", "body": map[string]any{"name": "a"}})
				if len(asked) != 0 || f.writes() != 1 {
					t.Fatalf("%v: a single create was asked about (%v) or not sent", versions, asked)
				}
				_, isErr, text := call(t, cs, c.tool, c.args)
				if len(asked) != 1 || !strings.Contains(asked[0], c.want) || !strings.Contains(asked[0], "Reason: gone") {
					t.Fatalf("%v %s: asked %q", versions, c.tool, asked)
				}
				if accept && (isErr || f.writes() != 2) {
					t.Errorf("%v %s accepted: %v %d writes %s", versions, c.tool, isErr, f.writes(), text)
				}
				if !accept && (!isErr || f.writes() != 1) {
					t.Errorf("%v %s declined: %v %d writes", versions, c.tool, isErr, f.writes())
				}
			}
		}
	}
}

// A client without elicitation keeps the old behaviour: the delete is sent.
func TestDeleteWithoutElicitation(t *testing.T) {
	cs, f := featureSession(t, "4.7.6", nil, nil)
	if _, isErr, text := call(t, cs, "netbox_site_write", map[string]any{"action": "delete", "id": 5, "reason": "gone"}); isErr || f.writes() != 1 {
		t.Fatalf("delete: %v %s %d writes", isErr, text, f.writes())
	}
}

// An approval binds the exact call and is single-use: a retry with other
// arguments, a replayed or declined approval, or no or forged request state
// is refused and sends nothing; the matching retry goes ahead.
func TestApprovalBound(t *testing.T) {
	cs, f := featureSession(t, "4.7.6", nil, &mcp.ClientOptions{
		Capabilities:   &mcp.ClientCapabilities{Elicitation: &mcp.ElicitationCapabilities{}},
		MultiRoundTrip: &mcp.MultiRoundTripOptions{Disabled: true}})
	ctx := context.Background()
	args := map[string]any{"action": "delete", "id": 5, "reason": "gone"}
	first := func() string {
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "netbox_site_write", Arguments: args})
		if err != nil || !res.NeedsInput() || res.RequestState == "" {
			t.Fatalf("first call: %v, %+v", err, res)
		}
		return res.RequestState
	}
	retry := func(args map[string]any, state, answer string) bool {
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "netbox_site_write", Arguments: args,
			InputResponses: mcp.InputResponseMap{confirmID: &mcp.ElicitResult{Action: answer}}, RequestState: state})
		if err != nil {
			t.Fatal(err)
		}
		return res.IsError
	}
	state := first()
	for name, a := range map[string]map[string]any{
		"other reason": {"action": "delete", "id": 5, "reason": "other"},
		"other id":     {"action": "delete", "id": 6, "reason": "gone"},
	} {
		if !retry(a, state, "accept") {
			t.Errorf("%s: accepted", name)
		}
	}
	for name, s := range map[string]string{"no state": "", "forged state": "AAAA"} {
		if !retry(args, s, "accept") {
			t.Errorf("%s: accepted", name)
		}
	}
	if f.writes() != 0 {
		t.Fatalf("%d writes before the matching retry", f.writes())
	}
	if retry(args, state, "accept") || f.writes() != 1 {
		t.Fatalf("matching retry refused, %d writes", f.writes())
	}
	if !retry(args, state, "accept") || f.writes() != 1 {
		t.Errorf("replayed approval accepted, %d writes", f.writes())
	}
	declined := first()
	if !retry(args, declined, "decline") || !retry(args, declined, "accept") || f.writes() != 1 {
		t.Errorf("a declined approval was usable afterwards, %d writes", f.writes())
	}
}

// Ticking "batch" lets the same call on other objects through for
// approvalTTL; any other argument still asks.
func TestBatchApproval(t *testing.T) {
	t.Cleanup(func() { batches.Lock(); batches.m = map[string]time.Time{}; batches.Unlock() })
	asked := 0
	cs, f := featureSession(t, "4.7.6", nil, &mcp.ClientOptions{
		ElicitationHandler: func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			asked++
			return &mcp.ElicitResult{Action: "accept", Content: map[string]any{"batch": true}}, nil
		}})
	for i, c := range []struct {
		args  map[string]any
		asked int
	}{
		{map[string]any{"action": "delete", "id": 5, "reason": "gone"}, 1},
		{map[string]any{"action": "delete", "id": 6, "reason": "gone"}, 1},  // other object: batched
		{map[string]any{"action": "delete", "id": 7, "reason": "other"}, 2}, // other reason: asks
	} {
		if _, isErr, text := call(t, cs, "netbox_site_write", c.args); isErr || asked != c.asked || f.writes() != i+1 {
			t.Errorf("%v: isErr=%v asked=%d writes=%d %s", c.args, isErr, asked, f.writes(), text)
		}
	}
}
