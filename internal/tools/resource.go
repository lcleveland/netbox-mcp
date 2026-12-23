package tools

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Resource is one first-class tool over a NetBox list endpoint.
// Adding a tool is adding an entry to the table; there is no per-resource code.
type Resource struct {
	Name        string // tool name, netbox_<model>
	Group       string
	Path        string // list endpoint, e.g. /api/ipam/prefixes/
	Title       string
	Description string         // what it is and useful filters; action help is appended
	ReadOnly    bool           // only list/get, whatever the flags say
	GetQuery    string         // query sent on get, e.g. omit=config_context
	Since       int            // the 4.x minor the endpoint first appeared in, if after the 4.7 floor
	Newer       map[string]int // filter or body keys added after 4.7, with the 4.x minor that added them
}

type Action string

const (
	List   Action = "list"
	Get    Action = "get"
	Create Action = "create"
	Update Action = "update"
	Delete Action = "delete"
)

func (a Action) write() bool { return a == Create || a == Update || a == Delete }

// Input is shared by every resource tool.
type Input struct {
	Action     Action         `json:"action" jsonschema:"what to do"`
	ID         int            `json:"id,omitempty" jsonschema:"object id for get, and for single-object update/delete"`
	Query      map[string]any `json:"query,omitempty" jsonschema:"list filters as NetBox query params, e.g. {\"site\": \"hq\", \"q\": \"core\", \"tag\": [\"a\",\"b\"]}"`
	Fields     string         `json:"fields,omitempty" jsonschema:"list only: comma-separated fields to return instead of the default brief objects"`
	Limit      int            `json:"limit,omitempty" jsonschema:"list only: max objects (default 50, max 200)"`
	Offset     int            `json:"offset,omitempty" jsonschema:"list only: skip this many objects (use next_offset from the previous page)"`
	Body       any            `json:"body,omitempty" jsonschema:"create/update: an object, or an array for bulk (bulk update objects need id). delete: optional array of ids for bulk delete"`
	Reason     string         `json:"reason,omitempty" jsonschema:"required for create/update/delete: why, recorded as the NetBox changelog message"`
	IfMatch    string         `json:"if_match,omitempty" jsonschema:"single update only: the _etag from get; the update fails if the object changed since"`
	Include    string         `json:"include,omitempty" jsonschema:"get/list, NetBox 4.8+: comma-separated optional fields to add, mostly related objects in brief form, with dotted paths for nested ones, e.g. interfaces.ip_addresses on a device"`
	Omit       string         `json:"omit,omitempty" jsonschema:"get/list: comma-separated fields to leave out, dotted for nested ones (4.8+), e.g. interfaces.device"`
	Background bool           `json:"background,omitempty" jsonschema:"bulk create/update/delete only: run it as a NetBox background job; returns 202 with the job, whose outcome netbox_job get reports"`
}

// allowedActions filters a resource's actions by the operator's verb flags.
func (d Deps) allowedActions(readOnly bool) []Action {
	acts := []Action{List, Get}
	if readOnly {
		return acts
	}
	if d.Config.AllowCreate {
		acts = append(acts, Create)
	}
	if d.Config.AllowUpdate {
		acts = append(acts, Update)
	}
	if d.Config.AllowDelete {
		acts = append(acts, Delete)
	}
	return acts
}

// registerResource registers the read actions as r.Name and the enabled
// write actions, if any, as r.Name+"_write", so a client can allow the one
// and ask before the other. It enforces the verb flags three times: the
// action enum omits disabled actions, the description never mentions them,
// and the handler refuses them. Only the last is load-bearing; the first two
// stop the model trying.
func registerResource(s *mcp.Server, d Deps, r Resource) error {
	all := d.allowedActions(r.ReadOnly)
	reads := slices.DeleteFunc(slices.Clone(all), Action.write)
	writes := slices.DeleteFunc(slices.Clone(all), func(a Action) bool { return !a.write() })
	if err := addResourceTool(s, d, r, r.Name, reads, len(writes) > 0); err != nil {
		return err
	}
	if len(writes) == 0 {
		return nil
	}
	return addResourceTool(s, d, r, r.Name+"_write", writes, false)
}

// Params that only reads, or only writes, take; each is dropped from the
// other tool's schema.
var (
	readParams  = []string{"query", "fields", "limit", "offset", "include", "omit"}
	writeParams = []string{"body", "reason", "if_match", "background"}
)

func addResourceTool(s *mcp.Server, d Deps, r Resource, name string, actions []Action, hasWriteTool bool) error {
	schema, err := jsonschema.For[Input](nil)
	if err != nil {
		return err
	}
	schema.Properties["action"].Enum = make([]any, len(actions))
	for i, a := range actions {
		schema.Properties["action"].Enum[i] = string(a)
	}
	schema.Required = []string{"action"}
	writes := slices.ContainsFunc(actions, Action.write)
	drop := writeParams
	if writes {
		drop = readParams
	}
	for _, p := range drop {
		delete(schema.Properties, p)
	}
	desc := r.Description + actionHelp(actions, d.Config.MaxBulk, r.ReadOnly)
	switch {
	case writes:
		desc = r.Title + " writes; read them with " + r.Name + ". " + desc
	case hasWriteTool:
		desc += " Writes go through " + r.Name + "_write."
	}

	tr := r
	tr.Name = name
	mcp.AddTool(s, &mcp.Tool{
		Name:        name,
		Title:       r.Title,
		Description: desc,
		InputSchema: schema,
		Annotations: &mcp.ToolAnnotations{
			ReadOnlyHint:    !writes,
			DestructiveHint: new(slices.Contains(actions, Delete)),
			OpenWorldHint:   new(true),
		},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
		if !slices.Contains(actions, in.Action) {
			return nil, nil, fmt.Errorf("action %q is not available on %s (enabled: %s)", in.Action, name, joinActions(actions))
		}
		return d.resourceCall(ctx, req, tr, in)
	})
	return nil
}

// gate refuses an endpoint, filter, body field or param the server is too
// old for.
func (d Deps) gate(ctx context.Context, r Resource, in Input) error {
	if r.Since > 0 {
		if err := d.needs(ctx, r.Since, r.Name); err != nil {
			return err
		}
	}
	if in.Include != "" {
		if err := d.needs(ctx, 8, "include"); err != nil {
			return err
		}
	}
	keys := slices.Collect(maps.Keys(in.Query))
	objs, _ := in.Body.([]any)
	if m, ok := in.Body.(map[string]any); ok {
		objs = []any{m}
	}
	for _, o := range objs {
		if m, ok := o.(map[string]any); ok {
			keys = slices.AppendSeq(keys, maps.Keys(m))
		}
	}
	for _, k := range keys {
		k, _, _ = strings.Cut(k, "__") // lookups such as classification__n
		if minor := r.Newer[k]; minor > 0 {
			if err := d.needs(ctx, minor, k+" on "+r.Name); err != nil {
				return err
			}
		}
	}
	return nil
}

// addParam appends comma-separated values to a query param.
func addParam(q url.Values, k, v string) {
	if v == "" {
		return
	}
	if old := q.Get(k); old != "" {
		v = old + "," + v
	}
	q.Set(k, v)
}

func (d Deps) resourceCall(ctx context.Context, req *mcp.CallToolRequest, r Resource, in Input) (*mcp.CallToolResult, any, error) {
	if err := d.gate(ctx, r, in); err != nil {
		return nil, nil, err
	}
	item := func(id int) string { return r.Path + strconv.Itoa(id) + "/" }
	switch in.Action {
	case List:
		query := maps.Clone(in.Query)
		if query == nil {
			query = map[string]any{}
		}
		for k, v := range map[string]string{"include": in.Include, "omit": in.Omit} {
			if v != "" {
				query[k] = v
			}
		}
		out, err := d.list(ctx, r.Path, query, in.Fields, in.Limit, in.Offset)
		return nil, out, err
	case Get:
		if in.ID <= 0 {
			return nil, nil, errors.New("get needs id")
		}
		q, err := url.ParseQuery(r.GetQuery)
		if err != nil {
			return nil, nil, err
		}
		addParam(q, "include", in.Include)
		addParam(q, "omit", in.Omit)
		resp, err := d.Client.Do(ctx, http.MethodGet, item(in.ID), q, nil, nil)
		if err != nil {
			return nil, nil, err
		}
		v, err := resp.Decode()
		if err != nil {
			return nil, nil, err
		}
		m, _ := strip(v).(map[string]any)
		if m != nil {
			capObject(m)
		}
		if m != nil && resp.Header.Get("ETag") != "" {
			m["_etag"] = resp.Header.Get("ETag")
		}
		return nil, m, nil
	}

	// Writes.
	w := write{tool: r.Name, action: string(in.Action), reason: in.Reason, body: in.Body}
	switch in.Action {
	case Create:
		if in.Body == nil {
			return nil, nil, errors.New("create needs body")
		}
		w.method, w.path = http.MethodPost, r.Path
	case Update:
		if in.Body == nil {
			return nil, nil, errors.New("update needs body")
		}
		w.method, w.path = http.MethodPatch, r.Path
		if in.ID > 0 {
			w.path = item(in.ID)
		}
		if in.IfMatch != "" {
			if in.ID <= 0 {
				return nil, nil, errors.New("if_match applies only to a single update with id")
			}
			w.hdr = http.Header{"If-Match": {in.IfMatch}}
		}
	case Delete:
		w.method, w.path = http.MethodDelete, r.Path
		if in.ID > 0 {
			w.path, w.body = item(in.ID), map[string]any{}
		} else if in.Body == nil {
			return nil, nil, errors.New("delete needs id, or body with an array of ids")
		}
	}
	if in.Background {
		if _, bulk := in.Body.([]any); !bulk || in.ID > 0 {
			return nil, nil, errors.New("background applies only to bulk writes: give body as an array and no id")
		}
		w.query = url.Values{"background": {"true"}}
	}
	target := "id " + strconv.Itoa(in.ID)
	if in.ID <= 0 {
		target = describeBody(in.Body)
	}
	if ask, err := d.confirm(ctx, req, w, in.Action == Delete, target, in); ask != nil || err != nil {
		return ask, nil, err
	}
	out, err := d.doWrite(ctx, w)
	return nil, out, err
}

func actionHelp(actions []Action, maxBulk int, readOnly bool) string {
	var b strings.Builder
	b.WriteString("\n\nActions: " + joinActions(actions) + ".")
	if !slices.ContainsFunc(actions, Action.write) {
		b.WriteString(" list returns brief objects by default (pass fields for specific ones) with count and next_offset; get returns the full object plus _etag.")
		if readOnly {
			b.WriteString(" This object type is read-only.")
		}
		return b.String()
	}
	fmt.Fprintf(&b, " Writes require reason (stored as the changelog message). body may be an array of up to %d objects for an all-or-nothing bulk write.", maxBulk)
	b.WriteString(" Writing tags replaces the whole set; use add_tags/remove_tags to change it incrementally. Tags are given by id or name. custom_fields on update are merged into existing values; look up definitions with netbox_custom_field. Selection custom fields read back as {value, label} but are written as the raw value.")
	if slices.Contains(actions, Update) {
		b.WriteString(" Pass if_match (the _etag from get) to avoid overwriting a concurrent edit.")
	}
	var off []string
	for _, a := range []Action{Create, Update, Delete} {
		if !slices.Contains(actions, a) {
			off = append(off, string(a))
		}
	}
	if len(off) > 0 {
		b.WriteString(" " + strings.Join(off, "/") + " is disabled by the operator.")
	}
	return b.String()
}

func joinActions(as []Action) string {
	s := make([]string, len(as))
	for i, a := range as {
		s[i] = string(a)
	}
	return strings.Join(s, ", ")
}
