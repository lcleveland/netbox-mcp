package tools

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// confirm asks the person in the client before a delete or a bulk write,
// when the client supports elicitation; a client without it gets the write
// as before (reason and verb flags only). A request on protocol 2026-07-28 or
// later may not be answered with a server request mid-call, so there the
// question goes back as an input-required result (MRTR) whose request state
// binds the approval to this exact call; the client answers and retries.
// Older sessions get an elicitation request. It returns the result to send
// back, nil to go on, or an error when the person said no or the answer does
// not belong to this call.
func (d Deps) confirm(ctx context.Context, req *mcp.CallToolRequest, w write, isDelete bool, target string, in any) (*mcp.CallToolResult, error) {
	arr, bulk := w.body.([]any)
	if !isDelete && !bulk {
		return nil, nil
	}
	if req == nil || req.Session == nil || req.Params == nil {
		return nil, nil
	}
	if req.Params.InputResponses != nil || req.Params.RequestState != "" {
		if err := redeemApproval(req.Params.RequestState, w.tool, w.action, in); err != nil {
			return nil, err
		}
		res, _ := req.Params.InputResponses[confirmID].(*mcp.ElicitResult)
		return nil, allowedMaybeBatch(res, w, in)
	}
	if c := req.ClientCapabilities(); c == nil || c.Elicitation == nil {
		return nil, nil
	}
	// Refusals that need no NetBox call come first, so nobody approves a
	// write that is then refused.
	if strings.TrimSpace(w.reason) == "" || len(arr) > d.Config.MaxBulk {
		return nil, nil
	}
	if batched(w, in) {
		return nil, nil
	}
	q := &mcp.ElicitParams{
		Message: fmt.Sprintf("Allow %s %s on %s?\nReason: %s", w.tool, w.action, target, strings.TrimSpace(w.reason)),
		RequestedSchema: map[string]any{"type": "object", "properties": map[string]any{
			"batch": map[string]any{"type": "boolean", "default": false, "title": "Apply to the rest of this batch",
				"description": "For 10 minutes, the same action, reason and settings on other objects run without asking"},
		}},
	}
	// The per-request _meta version is stamped only by clients speaking
	// 2026-07-28 or later, and is the negotiated one.
	if v, _ := req.Params.GetMeta()[mcp.MetaKeyProtocolVersion].(string); v >= "2026-07-28" {
		return &mcp.CallToolResult{InputRequests: mcp.InputRequestMap{confirmID: q}, RequestState: issueApproval(w.tool, w.action, in)}, nil
	}
	res, err := req.Session.Elicit(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("could not ask for confirmation in the client (%w); nothing was changed", err)
	}
	return nil, allowedMaybeBatch(res, w, in)
}

// batches holds the calls approved "for the rest of this batch", keyed by
// tool, action and arguments without the target (id, parent_id), until they
// expire.
var batches = struct {
	sync.Mutex
	m map[string]time.Time
}{m: map[string]time.Time{}}

func batchKey(w write, in any) (string, bool) {
	b, _ := json.Marshal(in)
	var args map[string]any
	if json.Unmarshal(b, &args) != nil {
		return "", false
	}
	delete(args, "id")
	delete(args, "parent_id")
	b, err := json.Marshal(args)
	return w.tool + "\x00" + w.action + "\x00" + string(b), err == nil
}

func batched(w write, in any) bool {
	k, ok := batchKey(w, in)
	batches.Lock()
	defer batches.Unlock()
	return ok && time.Now().Before(batches.m[k])
}

// allowedMaybeBatch is personAllowed, and records a batch approval when the
// person ticked it.
func allowedMaybeBatch(res *mcp.ElicitResult, w write, in any) error {
	if err := personAllowed(res); err != nil {
		return err
	}
	if k, ok := batchKey(w, in); ok && res.Content["batch"] == true {
		batches.Lock()
		batches.m[k] = time.Now().Add(approvalTTL)
		batches.Unlock()
	}
	return nil
}

// describeBody names the objects of a bulk body for the question.
func describeBody(b any) string {
	arr, ok := b.([]any)
	if !ok {
		return "one object"
	}
	var ids []string
	for _, x := range arr {
		if m, ok := x.(map[string]any); ok {
			x = m["id"]
		}
		if f, ok := x.(float64); ok {
			ids = append(ids, strconv.FormatFloat(f, 'f', -1, 64))
		}
	}
	s := fmt.Sprintf("%d objects", len(arr))
	if len(ids) > 10 {
		ids = append(ids[:10], "...")
	}
	if len(ids) > 0 {
		s += " (ids " + strings.Join(ids, ", ") + ")"
	}
	return s
}

const (
	confirmID   = "confirm_write"
	approvalTTL = 10 * time.Minute
)

// approvalKey signs request states; per process, so a restart voids pending
// approvals.
var approvalKey = func() []byte {
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		panic(err)
	}
	return k
}()

// spentApprovals holds the nonces of redeemed approvals until they expire.
var spentApprovals = struct {
	sync.Mutex
	m map[string]time.Time
}{m: map[string]time.Time{}}

// approvalMAC signs head (nonce and issue time) with the call: tool, action
// and every argument, reason included, as JSON (struct fields in order, map
// keys sorted).
func approvalMAC(head []byte, tool, action string, in any) []byte {
	args, _ := json.Marshal(in)
	h := hmac.New(sha256.New, approvalKey)
	h.Write(head)
	h.Write([]byte(tool + "\x00" + action + "\x00"))
	h.Write(args)
	return h.Sum(nil)
}

// issueApproval is the request state for one approval of this call.
func issueApproval(tool, action string, in any) string {
	head := make([]byte, 24)
	if _, err := rand.Read(head[:16]); err != nil {
		panic(err)
	}
	binary.BigEndian.PutUint64(head[16:], uint64(time.Now().Unix()))
	return base64.RawURLEncoding.EncodeToString(append(head, approvalMAC(head, tool, action, in)...))
}

// redeemApproval accepts state once, for the call it was issued for, within
// approvalTTL. A decline spends it too.
func redeemApproval(state, tool, action string, in any) error {
	raw, err := base64.RawURLEncoding.DecodeString(state)
	if err != nil || len(raw) != 24+sha256.Size {
		return errors.New("the confirmation answer carries no valid request state; nothing was changed. Call again to be asked")
	}
	head := raw[:24]
	if !hmac.Equal(raw[24:], approvalMAC(head, tool, action, in)) {
		return errors.New("the confirmation was given for a different call (tool, action, arguments or reason changed); nothing was changed. Call again to be asked")
	}
	issued := time.Unix(int64(binary.BigEndian.Uint64(head[16:])), 0)
	if time.Since(issued) > approvalTTL {
		return errors.New("the confirmation has expired; nothing was changed. Call again to be asked")
	}
	spentApprovals.Lock()
	defer spentApprovals.Unlock()
	for n, t := range spentApprovals.m {
		if time.Since(t) > approvalTTL {
			delete(spentApprovals.m, n)
		}
	}
	if _, used := spentApprovals.m[string(head[:16])]; used {
		return errors.New("the confirmation was already used; nothing was changed. Call again to be asked")
	}
	spentApprovals.m[string(head[:16])] = issued
	return nil
}

// personAllowed refuses unless the person accepted.
func personAllowed(res *mcp.ElicitResult) error {
	if res == nil || res.Action != "accept" {
		action := "no answer"
		if res != nil {
			action = res.Action
		}
		return fmt.Errorf("the person in the client did not allow it (%s); nothing was changed", action)
	}
	return nil
}
