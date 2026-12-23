# netbox-mcp

An MCP server for [NetBox](https://netboxlabs.com/docs/netbox/) 4.7+, written in Go. It serves over stdio or streamable HTTP and is packaged as a Nix flake with a NixOS module.

The server is read-only by default. Writes are enabled per verb, and every write carries a reason that NetBox records in its changelog.

## Tools

| Group | Tools |
|---|---|
| core (always on) | `netbox_status` (connectivity/token/version probe), `netbox_api` (GET any `/api/` path), `netbox_api_write` (POST/PATCH/PUT/DELETE, verb-gated) |
| ipam | `netbox_prefix`, `netbox_ip_address`, `netbox_ip_range`, `netbox_vlan`, `netbox_vlan_group`, `netbox_vrf`, `netbox_service`, `netbox_service_template`, `netbox_available` (free IPs, prefixes, VLANs, and MACs on 4.8+), `netbox_available_write` (allocate them) |
| dcim | `netbox_site`, `netbox_location`, `netbox_rack`, `netbox_rack_group`, `netbox_device`, `netbox_interface`, `netbox_cable`, `netbox_manufacturer`, `netbox_device_type`, `netbox_device_role`, `netbox_platform`, `netbox_module`, `netbox_inventory_item`, `netbox_mac_address`, `netbox_mac_block` (4.8+), `netbox_module_bay_type`, `netbox_cooling_source`, `netbox_cooling_feed`, `netbox_cooling_intake`, `netbox_cooling_outflow`, `netbox_virtual_chassis`, `netbox_trace` (cable trace from an interface; paths through front/rear ports) |
| circuits | `netbox_provider`, `netbox_provider_account`, `netbox_circuit_type`, `netbox_circuit`, `netbox_circuit_termination` |
| tenancy | `netbox_tenant`, `netbox_contact`, `netbox_contact_assignment` |
| virtualization | `netbox_virtual_machine`, `netbox_virtual_machine_type`, `netbox_vm_interface` |
| extras | `netbox_journal_entry`, `netbox_tag`, `netbox_object_change` (changelog, read-only), `netbox_custom_field` (definitions, read-only), `netbox_job` (background jobs, read-only) |
| vpn | `netbox_l2vpn`, `netbox_l2vpn_termination`, `netbox_tunnel`, `netbox_tunnel_termination` |

Every tool that can write is named `*_write`; every other tool is read-only. Each resource tool `netbox_<object>` takes `action: list|get`, and its `netbox_<object>_write` twin, registered when a write verb is enabled, takes `action: create|update|delete` (the enabled ones). `netbox_object_change`, `netbox_custom_field` and `netbox_job` have no `_write` tool. In Claude Code, allow the read tools by name and leave each `*_write` tool to prompt; the NixOS module installs exactly that (see below), from `internal/tools/claude_read_tools.json`, which a test keeps equal to the served read tools.

Resource actions:
- `list` returns brief objects unless you pass `fields`. It caps results at 200 items and 60 KiB, and adds a `_truncation` note when it has to cut.
- `get` returns the full object plus its `_etag`. Device and VM `get` leave out `config_context` (NetBox 4.7 always sends it, and it can be large); site and provider `get` ask for `asns`, which 4.8 no longer sends by default.
- `include` (NetBox 4.8+) adds optional fields, mostly related objects, with dotted paths for nested ones: `{"action": "get", "id": 7, "include": "interfaces.ip_addresses", "omit": "interfaces.device"}`. `omit` leaves fields out.
- `background: true` runs a bulk write (body array) as a NetBox background job. NetBox answers 202 at once and validates in the worker, so check the outcome with `netbox_job get`. NetBox 4.8 deletes the result 24 hours after the job ends.

**Version.** NetBox 4.7 is the floor. A 4.8-only endpoint, filter, body field or parameter (`netbox_mac_block`, `kind: mac`, prefix `classification`, interface `lag_mode`/`lag_hash_policy`, `include`, ...) is refused on 4.7 with an error naming the version, because NetBox 4.7 would ignore it and answer as if it applied (an ignored filter returns everything). The server reads the version from `/api/status/` once, when it first needs it.

## Configuration

| Flag | Env | Default |
|---|---|---|
| `--url` | `NETBOX_URL` | required |
| `--api-token-file` | `NETBOX_API_TOKEN_FILE` | see below |
| `--allow-create`, `--allow-update`, `--allow-delete` | | all off |
| `--max-bulk` | | 50 |
| `--tool-groups` | | all |
| `--stdio` / `--http` | | stdio |
| `--addr`, `--path` | | `127.0.0.1:8231`, `/mcp` |
| `--http-auth-token-file` | `NETBOX_MCP_HTTP_AUTH_TOKEN_FILE` | none (a non-loopback listener requires one) |
| `--request-timeout`, `--log-level` | `NETBOX_MCP_LOG_LEVEL` | `30s`, `info` |

**Token.** Use a NetBox v2 token (`nbt_<key>.<token>`) belonging to a dedicated user whose object permissions are scoped to what the server should touch. The server looks for it in this order:
1. `--api-token-file`
2. `NETBOX_API_TOKEN_FILE`
3. `NETBOX_API_TOKEN` (logs a warning)
4. the systemd credential `api-token`

There is no flag that takes the token directly.

**Write safety.** These rules cover every `*_write` tool:
- A disabled verb is removed from the tool schemas and also rejected by the handler.
- `netbox_api_write` refuses writes under `/api/users/` (users, groups, permissions, tokens) and every call to `/api/users/tokens/provision/`.
- Every write requires `reason`, which is sent as `changelog_message`.
- Bulk arrays are all-or-nothing and capped at `--max-bulk`.
- Updates accept `if_match`, which is sent as `If-Match`.
- Deletes and bulk writes are confirmed by the person in the client, when the client supports elicitation. On protocol 2026-07-28 the question goes back as an input-required result whose request state is an HMAC (per-process key) over the tool, action and every argument, reason included; the client's retry is accepted only if it matches, within 10 minutes, once, and a declined answer is spent too. Older sessions get an elicitation request. Clients without elicitation keep the rules above alone.
- Every write is audit-logged with NetBox's `X-Request-ID`. Look the change up with `netbox_object_change` and the query `{"request_id": ...}`.

## Nix

```nix
{
  inputs.netbox-mcp.url = "github:lcleveland/netbox-mcp";

  outputs = { nixpkgs, netbox-mcp, ... }: {
    nixosConfigurations.host = nixpkgs.lib.nixosSystem {
      modules = [
        netbox-mcp.nixosModules.default
        {
          services.netbox-mcp = {
            enable = true;
            url = "https://netbox.example.com";
            apiTokenFile = "/run/secrets/netbox-mcp-token"; # sops-nix / agenix
            allowCreate = true;
            allowUpdate = true;
          };
        }
      ];
    };
  };
}
```

The module:
- passes secrets through systemd `LoadCredential`, so they never reach the Nix store, argv or the environment;
- runs the service as a hardened DynamicUser;
- refuses a non-loopback listener without `bearerTokenFile`;
- installs `/etc/claude-code/managed-settings.d/netbox-mcp.json`, which allows the read tools by name; each `*_write` tool gets Claude Code's normal prompt, where "don't ask again" allows it for good. Set `claudeCode.serverName` if you added the server to Claude Code under another name, or `claudeCode.permissions = false` to skip it.

To install only the CLI for stdio use on a workstation, set `services.netbox-mcp.installCli = true;` and leave `enable` off.

### Claude Code (stdio)

```sh
claude mcp add netbox -e NETBOX_URL=https://netbox.example.com \
  -e NETBOX_API_TOKEN_FILE=$HOME/.config/netbox-mcp/token -- netbox-mcp
```

### Development

```sh
nix develop            # go, gopls, nixfmt
go test ./...
nix flake check        # package build + Go tests + module eval checks
nix build .#checks.x86_64-linux.vm-netbox   # VM test against a real NetBox (~7 min)
```

The design decisions are recorded in [Map: Go NetBox MCP server](https://github.com/lcleveland/netbox-mcp/issues/1). Research notes are in [`docs/research/`](docs/research/).
