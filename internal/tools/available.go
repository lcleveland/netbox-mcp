package tools

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type AvailableInput struct {
	Action   string `json:"action" jsonschema:"what to do"`
	Kind     string `json:"kind" jsonschema:"ip: free IPs in a prefix; ip_in_range: free IPs in an IP range; prefix: free child prefixes in a prefix; vlan: free VLAN IDs in a VLAN group; mac: free MAC addresses in a MAC block (NetBox 4.8+)"`
	ParentID int    `json:"parent_id" jsonschema:"id of the parent prefix, IP range, VLAN group or MAC block"`
	Limit    int    `json:"limit,omitempty" jsonschema:"list only: max results (default 50, max 200)"`
	Body     any    `json:"body,omitempty" jsonschema:"allocate: fields for the new object(s), e.g. {\"description\": \"...\"} for an IP, {\"prefix_length\": 24} for a prefix, {\"name\": \"...\"} for a VLAN; an array allocates several at once (all or nothing). Omit for one IP with defaults"`
	Reason   string `json:"reason,omitempty" jsonschema:"required for allocate: why, recorded as the NetBox changelog message"`
}

var availablePaths = map[string]string{
	"ip":          "/api/ipam/prefixes/%d/available-ips/",
	"ip_in_range": "/api/ipam/ip-ranges/%d/available-ips/",
	"prefix":      "/api/ipam/prefixes/%d/available-prefixes/",
	"vlan":        "/api/ipam/vlan-groups/%d/available-vlans/",
	"mac":         "/api/dcim/mac-blocks/%d/available-mac-addresses/",
}

// registerAvailable registers netbox_available for list and, when create is
// on, netbox_available_write for allocate.
func registerAvailable(s *mcp.Server, d Deps) error {
	desc := "Find free IP addresses, child prefixes, VLAN IDs or MAC addresses inside a parent prefix, IP range, VLAN group or MAC block (mac needs NetBox 4.8+)."
	if d.Config.AllowCreate {
		desc += " To allocate, use netbox_available_write."
	} else {
		desc += " Allocating is disabled by the operator (create is off)."
	}
	if err := addAvailable(s, d, "netbox_available", "list", "Free IPs, prefixes and VLANs", desc); err != nil {
		return err
	}
	if !d.Config.AllowCreate {
		return nil
	}
	return addAvailable(s, d, "netbox_available_write", "allocate", "Allocate free IPs, prefixes and VLANs", fmt.Sprintf(
		"Atomically create the next free IP address(es), child prefix(es), VLAN(s) or MAC address(es) inside a parent prefix, IP range, VLAN group or MAC block (mac needs NetBox 4.8+), "+
			"up to %d per call; all or nothing, and a conflict means the parent is full. Use it rather than list-then-create, which races other users. "+
			"Requires reason. See what is free with netbox_available.", d.Config.MaxBulk))
}

func addAvailable(s *mcp.Server, d Deps, name, action, title, desc string) error {
	schema, err := jsonschema.For[AvailableInput](nil)
	if err != nil {
		return err
	}
	schema.Properties["action"].Enum = []any{action}
	schema.Properties["kind"].Enum = []any{"ip", "ip_in_range", "prefix", "vlan", "mac"}
	schema.Required = []string{"action", "kind", "parent_id"}
	drop := []string{"body", "reason"}
	if action == "allocate" {
		drop = []string{"limit"}
	}
	for _, p := range drop {
		delete(schema.Properties, p)
	}

	mcp.AddTool(s, &mcp.Tool{
		Name:        name,
		Title:       title,
		Description: desc,
		InputSchema: schema,
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: action == "list", DestructiveHint: new(false), OpenWorldHint: new(true)},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in AvailableInput) (*mcp.CallToolResult, any, error) {
		if in.Action != action {
			return nil, nil, fmt.Errorf("action %q is not available on %s", in.Action, name)
		}
		tmpl, ok := availablePaths[in.Kind]
		if !ok {
			return nil, nil, fmt.Errorf("unknown kind %q", in.Kind)
		}
		if in.ParentID <= 0 {
			return nil, nil, errors.New("parent_id is required")
		}
		if in.Kind == "mac" {
			if err := d.needs(ctx, 8, "kind mac"); err != nil {
				return nil, nil, err
			}
		}
		path := fmt.Sprintf(tmpl, in.ParentID)
		switch {
		case in.Action == "list":
			limit := in.Limit
			if limit <= 0 {
				limit = defaultLimit
			}
			limit = min(limit, maxItems)
			resp, err := d.Client.Do(ctx, http.MethodGet, path, url.Values{"limit": {strconv.Itoa(limit)}}, nil, nil)
			if err != nil {
				return nil, nil, err
			}
			v, err := resp.Decode()
			if err != nil {
				return nil, nil, err
			}
			// available-prefixes ignores limit; enforce it here.
			if arr, ok := v.([]any); ok && len(arr) > limit {
				v = arr[:limit]
			}
			return nil, page(strip(v), 0), nil
		case in.Action == "allocate" && d.Config.AllowCreate:
			body := in.Body
			if body == nil {
				body = map[string]any{}
			}
			w := write{tool: name, action: "allocate", method: http.MethodPost, path: path, body: body, reason: in.Reason}
			if ask, err := d.confirm(ctx, req, w, false, in.Kind+" in parent "+strconv.Itoa(in.ParentID)+", "+describeBody(body), in); ask != nil || err != nil {
				return ask, nil, err
			}
			out, err := d.doWrite(ctx, w)
			return nil, out, err
		}
		return nil, nil, fmt.Errorf("action %q is not available", in.Action)
	})
	return nil
}
