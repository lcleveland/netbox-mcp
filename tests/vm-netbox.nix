# End-to-end: the NixOS module against a real NetBox in a VM. First boot runs
# NetBox's migrations, so this takes ~7 minutes; the other checks stay fast.
{ pkgs, self }:
let
  token = "nbt_mcptestkey01.0123456789abcdef0123456789abcdef01234567";
  seed = pkgs.writeText "seed.py" ''
    from users.models import Token, User
    from users.choices import TokenVersionChoices
    u = User.objects.create_superuser("mcp", "mcp@example.com", "unused-password")
    Token.objects.create(user=u, key="mcptestkey01", token="0123456789abcdef0123456789abcdef01234567", version=TokenVersionChoices.V2)
  '';
in
pkgs.testers.runNixOSTest {
  name = "netbox-mcp-vm";
  nodes.machine = {
    imports = [ self.nixosModules.netbox-mcp ];
    virtualisation.memorySize = 2048;
    services.netbox = {
      enable = true;
      package = pkgs.netbox;
      bind = "127.0.0.1:8001";
    };
    # A fixed test token; a real deployment uses sops-nix/agenix.
    environment.etc."netbox-mcp-token".text = token;
    services.netbox-mcp = {
      enable = true;
      url = "http://127.0.0.1:8001";
      apiTokenFile = "/etc/netbox-mcp-token";
      allowCreate = true;
    };
    environment.systemPackages = [ pkgs.jq ];
  };

  testScript = ''
    import json

    TOKEN = "${token}"
    machine.wait_for_unit("netbox.target")
    # LOGIN_REQUIRED makes anonymous API calls 403; any HTTP answer means up.
    machine.wait_until_succeeds("curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:8001/api/status/ | grep -qE '200|403'", timeout=900)
    machine.succeed("netbox-manage shell < ${seed}")
    machine.wait_for_unit("netbox-mcp.service")
    machine.wait_until_succeeds("curl -sf http://127.0.0.1:8231/healthz")

    sid = None
    def rpc(method, params=None, notify=False):
        global sid
        body = {"jsonrpc": "2.0", "method": method}
        if params is not None:
            body["params"] = params
        if not notify:
            body["id"] = 1
        machine.succeed("cat > /tmp/req.json << 'JSON'\n" + json.dumps(body) + "\nJSON")
        h = f"-H 'Mcp-Session-Id: {sid}'" if sid else ""
        out = machine.succeed(
            "curl -sS -D /tmp/hdr -H 'Content-Type: application/json' "
            f"-H 'Accept: application/json, text/event-stream' {h} "
            "--data @/tmp/req.json http://127.0.0.1:8231/mcp"
        )
        if sid is None:
            sid = machine.succeed("grep -i '^mcp-session-id:' /tmp/hdr | cut -d' ' -f2 | tr -d '\\r\\n'")
        if notify:
            return None
        lines = [l[5:].strip() for l in out.splitlines() if l.startswith("data:")]
        resp = json.loads(lines[-1] if lines else out)
        assert "error" not in resp, resp
        return resp["result"]

    def tool(name, args=None, want_error=False):
        r = rpc("tools/call", {"name": name, "arguments": args or {}})
        assert bool(r.get("isError")) == want_error, r
        return r.get("structuredContent") or r["content"][0]["text"]

    rpc("initialize", {"protocolVersion": "2025-06-18", "capabilities": {}, "clientInfo": {"name": "vm", "version": "0"}})
    rpc("notifications/initialized", notify=True)

    with subtest("status"):
        st = tool("netbox_status")
        assert st["authenticated"] and st["user"] == "mcp", st
        assert st["netbox_version"].startswith("4."), st

    with subtest("delete is off by default"):
        tools = {t["name"]: t for t in rpc("tools/list")["tools"]}
        assert tools["netbox_prefix"]["inputSchema"]["properties"]["action"]["enum"] == ["list", "get"]
        assert tools["netbox_prefix"]["annotations"]["readOnlyHint"]
        enum = tools["netbox_prefix_write"]["inputSchema"]["properties"]["action"]["enum"]
        assert enum == ["create"], enum
        assert "netbox_object_change_write" not in tools
        tool("netbox_api_write", {"method": "DELETE", "path": "/api/dcim/sites/1/", "reason": "x"}, want_error=True)

    with subtest("create with reason lands in the changelog"):
        out = tool("netbox_site_write", {"action": "create", "reason": "vm test site", "body": {"name": "VM Test", "slug": "vm-test"}})
        rid = out["request_id"]
        ch = tool("netbox_api", {"method": "GET", "path": "/api/core/object-changes/", "query": {"request_id": rid}})
        assert ch["count"] == 1 and ch["results"][0]["message"] == "vm test site", ch
        tool("netbox_site_write", {"action": "create", "body": {"name": "No Reason", "slug": "no-reason"}}, want_error=True)

    with subtest("get sends its default query"):
        site_id = tool("netbox_site", {"action": "list", "query": {"slug": "vm-test"}})["results"][0]["id"]
        assert "asns" in tool("netbox_site", {"action": "get", "id": site_id}), "include=asns broke site get"

    with subtest("4.7 endpoints answer; 4.8-only features refuse instead of being ignored"):
        for t in ["netbox_module_bay_type", "netbox_cooling_source", "netbox_cooling_feed", "netbox_cooling_intake",
                  "netbox_cooling_outflow", "netbox_l2vpn", "netbox_l2vpn_termination", "netbox_tunnel",
                  "netbox_tunnel_termination", "netbox_job"]:
            assert tool(t, {"action": "list"})["count"] >= 0, t
        for t, args in [("netbox_mac_block", {"action": "list"}),
                        ("netbox_prefix", {"action": "list", "query": {"classification": "private"}}),
                        ("netbox_site", {"action": "get", "id": site_id, "include": "racks"}),
                        ("netbox_available", {"action": "list", "kind": "mac", "parent_id": 1})]:
            assert "needs NetBox 4.8" in tool(t, args, want_error=True), t

    with subtest("background bulk create runs as a job"):
        out = tool("netbox_site_write", {"action": "create", "reason": "vm bg", "background": True,
                                   "body": [{"name": "BG One", "slug": "bg-one"}, {"name": "BG Two", "slug": "bg-two"}]})
        assert out["status"] == 202, out
        job = out["result"]["job"]["id"]
        import time
        for _ in range(60):
            j = tool("netbox_job", {"action": "get", "id": job})
            st = j["status"]["value"] if isinstance(j["status"], dict) else j["status"]
            if st in ("completed", "errored", "failed"):
                break
            time.sleep(1)
        assert st == "completed", j
        assert tool("netbox_site", {"action": "list", "query": {"slug": ["bg-one", "bg-two"]}})["count"] == 2

    with subtest("list and allocate"):
        p = tool("netbox_prefix_write", {"action": "create", "reason": "vm test", "body": {"prefix": "10.9.0.0/29"}})
        pid = p["result"]["id"]
        lst = tool("netbox_prefix", {"action": "list", "query": {"prefix": "10.9.0.0/29"}})
        assert lst["count"] == 1, lst
        ip = tool("netbox_available_write", {"action": "allocate", "kind": "ip", "parent_id": pid, "reason": "vm test"})
        assert ip["result"]["address"] == "10.9.0.1/29", ip

    with subtest("Claude Code permissions drop-in"):
        perms = json.loads(machine.succeed("cat /etc/claude-code/managed-settings.d/netbox-mcp.json"))["permissions"]
        assert list(perms) == ["allow"], perms
        assert "mcp__netbox__netbox_site" in perms["allow"] and not any(a.endswith("_write") or "*" in a for a in perms["allow"]), perms

    with subtest("token stays out of argv and environ"):
        pid = machine.succeed("systemctl show -p MainPID --value netbox-mcp").strip()
        machine.fail(f"tr '\\0' '\\n' < /proc/{pid}/cmdline | grep -F mcptestkey01")
        machine.fail(f"tr '\\0' '\\n' < /proc/{pid}/environ | grep -F mcptestkey01")
  '';
}
