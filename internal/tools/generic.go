package tools

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type APIInput struct {
	Method  string         `json:"method" jsonschema:"HTTP method"`
	Path    string         `json:"path" jsonschema:"NetBox REST path starting with /api/, e.g. /api/dcim/device-types/ or /api/plugins/<plugin>/..."`
	Query   map[string]any `json:"query,omitempty" jsonschema:"query params, e.g. {\"brief\": 1, \"limit\": 50, \"q\": \"core\"}"`
	Body    any            `json:"body,omitempty" jsonschema:"JSON body for POST/PATCH/PUT/DELETE; an array for bulk (all or nothing)"`
	Reason  string         `json:"reason,omitempty" jsonschema:"required for writes: why, recorded as the NetBox changelog message"`
	IfMatch string         `json:"if_match,omitempty" jsonschema:"PATCH/PUT on a single object: the ETag from a previous GET"`
}

func (d Deps) allowedMethods() []string {
	m := []string{http.MethodGet}
	if d.Config.AllowCreate {
		m = append(m, http.MethodPost)
	}
	if d.Config.AllowUpdate {
		m = append(m, http.MethodPatch, http.MethodPut)
	}
	if d.Config.AllowDelete {
		m = append(m, http.MethodDelete)
	}
	return m
}

// registerGeneric registers netbox_api for GET and, when any write verb is
// enabled, netbox_api_write for the others.
func registerGeneric(s *mcp.Server, d Deps) error {
	all := d.allowedMethods()
	if err := addGeneric(s, d, "netbox_api", all[:1]); err != nil {
		return err
	}
	if len(all) == 1 {
		return nil
	}
	return addGeneric(s, d, "netbox_api_write", all[1:])
}

func addGeneric(s *mcp.Server, d Deps, name string, methods []string) error {
	schema, err := jsonschema.For[APIInput](nil)
	if err != nil {
		return err
	}
	schema.Properties["method"].Enum = make([]any, len(methods))
	for i, m := range methods {
		schema.Properties["method"].Enum[i] = m
	}
	schema.Required = []string{"method", "path"}
	writes := methods[0] != http.MethodGet

	title := "NetBox REST API (generic)"
	desc := "Call any NetBox REST endpoint under /api/ for objects without a dedicated tool " +
		"(device types, platforms, circuits, clusters, plugins under /api/plugins/, ...). Prefer the netbox_* tools when one fits. " +
		"Allowed methods: " + strings.Join(methods, ", ") + "."
	if writes {
		delete(schema.Properties, "query")
		title = "NetBox REST API writes (generic)"
		desc += fmt.Sprintf(" Writes under /api/users/ are refused. Writes require reason (stored as the changelog message); bulk arrays are limited to %d objects. Read with netbox_api.", d.Config.MaxBulk)
	} else {
		for _, p := range []string{"body", "reason", "if_match"} {
			delete(schema.Properties, p)
		}
		desc += " Calls to /api/users/tokens/provision/ are refused. List responses are capped; pass brief or fields and a limit."
		if len(d.allowedMethods()) > 1 {
			desc += " Writes go through netbox_api_write."
		} else {
			desc += " Writes are disabled by the operator."
		}
	}

	mcp.AddTool(s, &mcp.Tool{
		Name:        name,
		Title:       title,
		Description: desc,
		InputSchema: schema,
		Annotations: &mcp.ToolAnnotations{
			ReadOnlyHint:    !writes,
			DestructiveHint: new(slices.Contains(methods, http.MethodDelete)),
			OpenWorldHint:   new(true),
		},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in APIInput) (*mcp.CallToolResult, any, error) {
		method := strings.ToUpper(in.Method)
		if !slices.Contains(methods, method) {
			return nil, nil, fmt.Errorf("method %q is not allowed (allowed: %s)", in.Method, strings.Join(methods, ", "))
		}
		path, err := apiPath(in.Path)
		if err != nil {
			return nil, nil, err
		}
		// NetBox account and credential admin stays out of the generic tool (#21).
		if lp := strings.ToLower(path); strings.HasPrefix(lp, "/api/users/") && (method != http.MethodGet || strings.HasPrefix(lp, "/api/users/tokens/provision/")) {
			return nil, nil, errors.New(name + " refuses writes under /api/users/ and any call to /api/users/tokens/provision/")
		}
		if method != http.MethodGet {
			w := write{tool: name, action: strings.ToLower(method), method: method, path: path, body: in.Body, reason: in.Reason}
			if in.IfMatch != "" {
				w.hdr = http.Header{"If-Match": {in.IfMatch}}
			}
			target := path
			if _, bulk := in.Body.([]any); bulk {
				target += " " + describeBody(in.Body)
			}
			if ask, err := d.confirm(ctx, req, w, method == http.MethodDelete, target, in); ask != nil || err != nil {
				return ask, nil, err
			}
			out, err := d.doWrite(ctx, w)
			return nil, out, err
		}
		q, err := toValues(in.Query)
		if err != nil {
			return nil, nil, err
		}
		resp, err := d.Client.Do(ctx, http.MethodGet, path, q, nil, nil)
		if err != nil {
			return nil, nil, err
		}
		v, err := resp.Decode()
		if err != nil {
			return nil, nil, err
		}
		v = strip(v)
		if m, ok := v.(map[string]any); ok && m["results"] == nil {
			return nil, m, nil // a single object
		}
		offset, _ := strconv.Atoi(q.Get("offset"))
		return nil, page(v, offset), nil
	})
	return nil
}

// apiPath confines the generic tool to NetBox's REST API: a relative path
// under /api/, with no traversal, encoding tricks, query or fragment.
func apiPath(p string) (string, error) {
	bad := errors.New("path must be a NetBox REST path like /api/dcim/devices/ (no host, query string, '..' or encoded characters)")
	if !strings.HasPrefix(p, "/api/") || strings.ContainsAny(p, "%?#\\ \t\r\n") || strings.Contains(p, "//") {
		return "", bad
	}
	for seg := range strings.SplitSeq(p, "/") {
		if seg == "." || seg == ".." {
			return "", bad
		}
	}
	if !strings.HasSuffix(p, "/") {
		p += "/" // NetBox requires the trailing slash
	}
	return p, nil
}
