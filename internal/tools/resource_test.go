package tools

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lcleveland/netbox-mcp/internal/config"
)

func enumOf(t *testing.T, cs sessionT, tool string) []string {
	return schemaEnum(t, cs, tool, "action")
}

func schemaEnum(t *testing.T, cs sessionT, tool, prop string) []string {
	t.Helper()
	tl := toolNames(t, cs)[tool]
	if tl == nil {
		return nil
	}
	b, _ := json.Marshal(tl.InputSchema)
	var s struct {
		Properties map[string]struct {
			Enum []string `json:"enum"`
		} `json:"properties"`
	}
	json.Unmarshal(b, &s)
	return s.Properties[prop].Enum
}

func TestListBriefFieldsAndStrip(t *testing.T) {
	var got []string
	cs := session(t, nil, func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.URL.RawQuery)
		fmt.Fprint(w, `{"count":120,"next":"http://x/?offset=50","results":[{"id":1,"url":"http://x/1/","display_url":"u","site":{"id":2,"url":"http://x/2/","name":"hq"},"custom_fields":{"url":"keep"}}]}`)
	})
	out, isErr, text := call(t, cs, "netbox_prefix", map[string]any{"action": "list", "query": map[string]any{"site": "hq", "tag": []any{"a", "b"}}})
	if isErr {
		t.Fatal(text)
	}
	if !strings.Contains(got[0], "brief=1") || !strings.Contains(got[0], "tag=a&tag=b") || !strings.Contains(got[0], "limit=50") {
		t.Errorf("query %q", got[0])
	}
	if out["count"] != float64(120) || out["next_offset"] != float64(1) {
		t.Errorf("paging: %v", out)
	}
	res := out["results"].([]any)[0].(map[string]any)
	if res["url"] != nil || res["display_url"] != nil || res["site"].(map[string]any)["url"] != nil || res["custom_fields"].(map[string]any)["url"] != "keep" {
		t.Errorf("url not stripped: %v", res)
	}

	call(t, cs, "netbox_prefix", map[string]any{"action": "list", "fields": "id,prefix", "limit": 5000, "offset": 50})
	if strings.Contains(got[1], "brief") || !strings.Contains(got[1], "fields=id%2Cprefix") || !strings.Contains(got[1], "limit=200") || !strings.Contains(got[1], "offset=50") {
		t.Errorf("fields query %q", got[1])
	}
}

func TestListTruncation(t *testing.T) {
	big := strings.Repeat("x", 1000)
	cs := session(t, nil, func(w http.ResponseWriter, r *http.Request) {
		var rs []string
		for i := range 200 {
			rs = append(rs, fmt.Sprintf(`{"id":%d,"description":%q}`, i, big))
		}
		fmt.Fprintf(w, `{"count":200,"next":null,"results":[%s]}`, strings.Join(rs, ","))
	})
	out, _, _ := call(t, cs, "netbox_device", map[string]any{"action": "list", "limit": 200})
	tr, ok := out["_truncation"].(map[string]any)
	n := len(out["results"].([]any))
	if !ok || n >= 200 || n == 0 || out["next_offset"] != float64(n) {
		t.Fatalf("truncation: n=%d %v", n, tr)
	}
}

func TestGetETag(t *testing.T) {
	cs := session(t, nil, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/dcim/devices/7/" || r.URL.RawQuery != "omit=config_context" {
			t.Errorf("get path %s?%s", r.URL.Path, r.URL.RawQuery)
		}
		w.Header().Set("ETag", `W/"2026-01-01"`)
		fmt.Fprint(w, `{"id":7,"name":"sw1","url":"x"}`)
	})
	out, _, _ := call(t, cs, "netbox_device", map[string]any{"action": "get", "id": 7})
	if out["_etag"] != `W/"2026-01-01"` || out["name"] != "sw1" || out["url"] != nil {
		t.Fatalf("get: %v", out)
	}
}

func TestVerbGating(t *testing.T) {
	calls := 0
	h := func(w http.ResponseWriter, r *http.Request) { calls++; fmt.Fprint(w, `{}`) }

	cs := session(t, nil, h)
	tools := toolNames(t, cs)
	if len(tools) != 4+len(Resources) {
		t.Errorf("tool count %d", len(tools))
	}
	if e := enumOf(t, cs, "netbox_prefix"); !slices.Equal(e, []string{"list", "get"}) {
		t.Errorf("read-only enum %v", e)
	}
	if !tools["netbox_prefix"].Annotations.ReadOnlyHint {
		t.Error("want ReadOnlyHint")
	}
	for _, a := range []string{"create", "update", "delete"} {
		_, isErr, _ := call(t, cs, "netbox_prefix", map[string]any{"action": a, "id": 1, "body": map[string]any{}, "reason": "r"})
		if !isErr {
			t.Errorf("%s allowed while disabled", a)
		}
	}
	if calls != 0 {
		t.Errorf("disabled writes reached NetBox %d times", calls)
	}

	cs = session(t, &config.Config{AllowUpdate: true}, h)
	if e := enumOf(t, cs, "netbox_prefix_write"); !slices.Equal(e, []string{"update"}) {
		t.Errorf("update-only enum %v", e)
	}
	if e := enumOf(t, cs, "netbox_object_change"); !slices.Equal(e, []string{"list", "get"}) {
		t.Errorf("read-only resource enum %v", e)
	}
	if !strings.Contains(toolNames(t, cs)["netbox_prefix_write"].Description, "create/delete is disabled") {
		t.Error("description should name disabled verbs")
	}
}

func TestResourceTable(t *testing.T) {
	seen := map[string]bool{}
	for _, r := range Resources {
		if seen[r.Name] || !strings.HasPrefix(r.Name, "netbox_") {
			t.Errorf("%s: duplicate or badly named", r.Name)
		}
		seen[r.Name] = true
		if !slices.Contains(config.Groups, r.Group) || r.Group == "core" {
			t.Errorf("%s: group %q is not a --tool-groups group", r.Name, r.Group)
		}
		if _, err := apiPath(r.Path); err != nil || !strings.HasSuffix(r.Path, "/") {
			t.Errorf("%s: bad path %q", r.Name, r.Path)
		}
		if !strings.Contains(r.Description, "Filters: ") {
			t.Errorf("%s: description lists no filters", r.Name)
		}
	}
}

func TestToolGroups(t *testing.T) {
	cs := session(t, &config.Config{Groups: []string{"tenancy"}}, nil)
	tools := toolNames(t, cs)
	if len(tools) != 5 || tools["netbox_status"] == nil || tools["netbox_api"] == nil || tools["netbox_tenant"] == nil || tools["netbox_contact_assignment"] == nil {
		t.Fatalf("tools %v", tools)
	}
}

func TestWrites(t *testing.T) {
	type req struct {
		method, path, ifMatch string
		body                  any
	}
	var reqs []req
	var logs bytes.Buffer
	cfg := &config.Config{AllowCreate: true, AllowUpdate: true, AllowDelete: true, MaxBulk: 2}
	cs := sessionLog(t, cfg, slog.New(slog.NewTextHandler(&logs, nil)), func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var body any
		json.Unmarshal(b, &body)
		reqs = append(reqs, req{r.Method, r.URL.Path, r.Header.Get("If-Match"), body})
		w.Header().Set("X-Request-ID", "rid-1")
		switch {
		case r.Header.Get("If-Match") == "stale":
			w.WriteHeader(412)
			fmt.Fprint(w, `{"detail":"Precondition failed."}`)
		case r.Method == "DELETE":
			w.WriteHeader(204)
		default:
			fmt.Fprint(w, `{"id":9,"url":"x"}`)
		}
	})

	// Missing reason never reaches NetBox.
	if _, isErr, text := call(t, cs, "netbox_vlan_write", map[string]any{"action": "create", "body": map[string]any{"vid": 10}}); !isErr || !strings.Contains(text, "reason") {
		t.Fatalf("missing reason: %v %s", isErr, text)
	}
	// Bulk cap.
	if _, isErr, _ := call(t, cs, "netbox_vlan_write", map[string]any{"action": "create", "reason": "r", "body": []any{map[string]any{}, map[string]any{}, map[string]any{}}}); !isErr {
		t.Fatal("bulk over cap allowed")
	}
	if len(reqs) != 0 {
		t.Fatalf("rejected writes reached NetBox: %v", reqs)
	}

	out, isErr, text := call(t, cs, "netbox_vlan_write", map[string]any{"action": "create", "reason": "new vlan", "body": map[string]any{"vid": 10, "name": "v10"}})
	if isErr || out["request_id"] != "rid-1" || out["result"].(map[string]any)["url"] != nil {
		t.Fatalf("create: %v %s", out, text)
	}
	if reqs[0].method != "POST" || reqs[0].path != "/api/ipam/vlans/" || reqs[0].body.(map[string]any)["changelog_message"] != "new vlan" {
		t.Errorf("create req %+v", reqs[0])
	}

	call(t, cs, "netbox_vlan_write", map[string]any{"action": "update", "id": 9, "reason": "rename", "if_match": `W/"x"`, "body": map[string]any{"name": "v"}})
	if r := reqs[1]; r.method != "PATCH" || r.path != "/api/ipam/vlans/9/" || r.ifMatch != `W/"x"` {
		t.Errorf("update req %+v", r)
	}
	_, isErr, text = call(t, cs, "netbox_vlan_write", map[string]any{"action": "update", "id": 9, "reason": "r", "if_match": "stale", "body": map[string]any{}})
	if !isErr || !strings.Contains(text, "Re-read") {
		t.Errorf("412: %v %s", isErr, text)
	}

	call(t, cs, "netbox_vlan_write", map[string]any{"action": "delete", "reason": "cleanup", "body": []any{1, 2}})
	if r := reqs[3]; r.method != "DELETE" || r.path != "/api/ipam/vlans/" || len(r.body.([]any)) != 2 ||
		r.body.([]any)[1].(map[string]any)["changelog_message"] != "cleanup" {
		t.Errorf("bulk delete req %+v", r)
	}

	// Bare tag names become {"name": ...}; ids pass through.
	call(t, cs, "netbox_vlan_write", map[string]any{"action": "update", "id": 9, "reason": "tag", "body": map[string]any{"add_tags": []any{"meraki-autovpn", 1}}})
	if got, _ := json.Marshal(reqs[4].body.(map[string]any)["add_tags"]); string(got) != `[{"name":"meraki-autovpn"},1]` {
		t.Errorf("add_tags sent %s", got)
	}

	if !strings.Contains(logs.String(), "request_id=rid-1") || !strings.Contains(logs.String(), "reason=\"new vlan\"") || strings.Contains(logs.String(), "v10") {
		t.Errorf("audit log: %s", logs.String())
	}
}

func TestCapObject(t *testing.T) {
	big := strings.Repeat("x", 1000)
	var ifs, mods []any
	for i := range 200 {
		ifs = append(ifs, map[string]any{"id": i, "description": big})
	}
	for i := range 3 {
		mods = append(mods, map[string]any{"id": i})
	}
	m := map[string]any{"id": 7, "interfaces": ifs, "modules": mods}
	capObject(m)
	tr, ok := m["_truncation"].(map[string]any)
	n := len(m["interfaces"].([]any))
	if !ok || n == 0 || n >= 200 || len(m["modules"].([]any)) != 3 || size(m) > maxBytes+1024 {
		t.Fatalf("cap: n=%d size=%d %v", n, size(m), tr)
	}
	if got := tr["lists"].(map[string]any)["interfaces"].(map[string]any); got["of"] != 200 || got["returned"] != n {
		t.Errorf("truncation note %v", got)
	}

	small := map[string]any{"id": 1, "tags": []any{"a"}}
	capObject(small)
	if small["_truncation"] != nil {
		t.Errorf("small object trimmed: %v", small)
	}
}

// With every write enabled, each tool that can write is named *_write and
// every other tool is read-only, so a client can allow the read tools by
// name (claude_read_tools.json) and leave *_write ones to prompt.
func TestWriteToolNaming(t *testing.T) {
	cfg := &config.Config{AllowCreate: true, AllowUpdate: true, AllowDelete: true}
	cs := session(t, cfg, nil)
	tools := toolNames(t, cs)
	if n := Register(mcp.NewServer(&mcp.Implementation{Name: "count"}, nil), Deps{Config: cfg}); n != len(tools) {
		t.Errorf("Register reports %d tools, %d listed", n, len(tools))
	}
	writers := 0
	var reads []string
	for name, tl := range tools {
		write := strings.HasSuffix(name, "_write")
		if !write {
			reads = append(reads, name)
		}
		if tl.Annotations == nil || tl.Annotations.ReadOnlyHint == write {
			t.Errorf("%s: ReadOnlyHint must be %v", name, !write)
		}
		enum := schemaEnum(t, cs, name, "action")
		if enum == nil {
			enum = schemaEnum(t, cs, name, "method")
		}
		for _, a := range enum {
			isWrite := Action(a).write() || a == "allocate" || (a != "GET" && strings.ToUpper(a) == a)
			if isWrite != write {
				t.Errorf("%s offers %s", name, a)
			}
		}
		if write {
			writers++
		}
	}
	if writers == 0 {
		t.Error("no _write tools registered")
	}
	checkReadTools(t, reads)
}
