package tools

// Resources is the first-class tool table. Everything else is reachable via
// netbox_api.
var Resources = []Resource{
	// ipam
	{Name: "netbox_prefix", Group: "ipam", Path: "/api/ipam/prefixes/", Title: "IP prefixes",
		Description: "IPv4/IPv6 prefixes (subnets). Filters: prefix, q, within, within_include, contains, vrf_id, site_id, vlan_id, status, role, tenant, tag, family (4|6), mask_length, " +
			"classification (NetBox 4.8+: public, private, shared, loopback, link-local, documentation, multicast, benchmarking, special-purpose; read-only, derived from the prefix). " +
			"For free space inside a prefix use netbox_available.",
		Newer: map[string]int{"classification": 8}},
	{Name: "netbox_ip_address", Group: "ipam", Path: "/api/ipam/ip-addresses/", Title: "IP addresses",
		Description: "Individual IP addresses (with mask). Filters: address, q, parent (prefix), vrf_id, device, device_id, virtual_machine, interface_id, status, role, dns_name, tenant, tag. " +
			"To find which device has an IP, list with address and read assigned_object."},
	{Name: "netbox_ip_range", Group: "ipam", Path: "/api/ipam/ip-ranges/", Title: "IP ranges",
		Description: "Ranges of IP addresses (start_address..end_address). Filters: q, start_address, end_address, contains, vrf_id, status, role, tenant, tag."},
	{Name: "netbox_vlan", Group: "ipam", Path: "/api/ipam/vlans/", Title: "VLANs",
		Description: "VLANs. Filters: vid, name, q, group_id, site_id, status, role, tenant, tag."},
	{Name: "netbox_vlan_group", Group: "ipam", Path: "/api/ipam/vlan-groups/", Title: "VLAN groups",
		Description: "VLAN groups (VLAN ID pools scoped to a site, location, rack, etc.). Filters: name, slug, q, scope_type, scope_id, tag."},
	{Name: "netbox_vrf", Group: "ipam", Path: "/api/ipam/vrfs/", Title: "VRFs",
		Description: "VRFs (routing tables). Filters: name, rd, q, tenant, tag."},
	{Name: "netbox_service", Group: "ipam", Path: "/api/ipam/services/", Title: "Services",
		Description: "Application services (listening ports) on devices, VMs or FHRP groups. Filters: name, q, device, device_id, virtual_machine, virtual_machine_id, ip_address_id, parent_object_type, parent_object_id, protocol (tcp|udp|sctp), port, port_mappings (e.g. tcp/443), tag. " +
			"Create needs parent_object_type (e.g. dcim.device), parent_object_id, name and port_mappings (e.g. [\"tcp/443\", \"udp/53\"]); protocol/ports are deprecated."},
	{Name: "netbox_service_template", Group: "ipam", Path: "/api/ipam/service-templates/", Title: "Service templates",
		Description: "Reusable service definitions (name plus port_mappings). Filters: name, q, protocol, port, port_mappings, tag."},

	// dcim
	{Name: "netbox_site", Group: "dcim", Path: "/api/dcim/sites/", Title: "Sites",
		Description: "Sites (buildings/campuses). Filters: name, slug, q, region, group, status, tenant, tag. get includes asns; on NetBox 4.8 a list returns none unless you pass include asns.",
		GetQuery:    "include=asns"},
	{Name: "netbox_location", Group: "dcim", Path: "/api/dcim/locations/", Title: "Locations",
		Description: "Locations within a site (floors, rooms; nested). Filters: name, slug, q, site_id, parent_id, status, tenant, tag."},
	{Name: "netbox_rack", Group: "dcim", Path: "/api/dcim/racks/", Title: "Racks",
		Description: "Equipment racks. Filters: name, q, site_id, location_id, group_id, status, role, tenant, tag."},
	{Name: "netbox_rack_group", Group: "dcim", Path: "/api/dcim/rack-groups/", Title: "Rack groups",
		Description: "Rack groups (free-form grouping of racks, independent of location). Filters: name, slug, q, tag. Racks reference one via group."},
	{Name: "netbox_device", Group: "dcim", Path: "/api/dcim/devices/", Title: "Devices",
		Description: "Physical devices (switches, servers, firewalls...). Filters: name, q, site_id, location_id, rack_id, role, manufacturer, device_type, platform, serial, asset_tag, status, primary_ip4, tenant, tag. " +
			"Creating a device needs name, device_type, role and site ids; replicate_components: false skips copying the device type's components (NetBox 4.8+). get leaves out config_context; read it with netbox_api GET /api/dcim/devices/<id>/?fields=config_context.",
		GetQuery: "omit=config_context",
		Newer:    map[string]int{"replicate_components": 8}},
	{Name: "netbox_interface", Group: "dcim", Path: "/api/dcim/interfaces/", Title: "Device interfaces",
		Description: "Interfaces on devices. Filters: device, device_id, name, q, type, enabled, mgmt_only, mac_address, vlan_id, cabled, connected, tag. " +
			"Set the primary MAC in the same create/update with mac_address (a MAC string; created if new, null clears) or primary_mac_address (an existing MAC id). " +
			"Breakout ports: channels on the parent is its number of channels; each channel is a subinterface of type channel with parent and channel_id. " +
			"LAG interfaces (type lag) take lag_mode and lag_hash_policy, also as filters (NetBox 4.8+).",
		Newer: map[string]int{"lag_mode": 8, "lag_hash_policy": 8}},
	{Name: "netbox_cable", Group: "dcim", Path: "/api/dcim/cables/", Title: "Cables",
		Description: "Cables between interfaces, ports and circuits. Filters: device, device_id, site_id, rack_id, type, status, label, color, tag. " +
			"a_terminations/b_terminations are lists of {object_type, object_id}."},
	{Name: "netbox_manufacturer", Group: "dcim", Path: "/api/dcim/manufacturers/", Title: "Manufacturers",
		Description: "Hardware manufacturers (vendors). Filters: name, slug, q, tag."},
	{Name: "netbox_device_type", Group: "dcim", Path: "/api/dcim/device-types/", Title: "Device types",
		Description: "Device models (make and model). Filters: model, slug, part_number, q, manufacturer, manufacturer_id, u_height, subdevice_role, airflow, end_of_life (date; __lt/__gte etc.), tag. " +
			"Creating a device type needs manufacturer id, model and slug."},
	{Name: "netbox_device_role", Group: "dcim", Path: "/api/dcim/device-roles/", Title: "Device roles",
		Description: "Device roles (core switch, firewall, server...; nested). Filters: name, slug, q, color, vm_role, parent_id, tag."},
	{Name: "netbox_platform", Group: "dcim", Path: "/api/dcim/platforms/", Title: "Platforms",
		Description: "Platforms (operating systems such as IOS, Junos, Windows; nested). Filters: name, slug, q, manufacturer, manufacturer_id, parent_id, tag."},
	{Name: "netbox_module", Group: "dcim", Path: "/api/dcim/modules/", Title: "Modules",
		Description: "Modules installed in device module bays (line cards, PSUs, transceivers). Filters: q, device, device_id, site_id, module_type, module_type_id, module_bay_id, manufacturer, serial, asset_tag, status, tag. " +
			"Creating a module needs device, module_bay and module_type ids. " +
			"Move an installed module, with its components and child modules, by updating module_bay (a bay on another device works only if its components carry no cables or device-scoped config); " +
			"a bay and a module type that both declare module bay types must share one."},
	{Name: "netbox_module_bay_type", Group: "dcim", Path: "/api/dcim/module-bay-types/", Title: "Module bay types",
		Description: "Kinds of module bay (an SFP28 cage, a PCIe x16 slot) assigned to module bays, bay templates and module types. Filters: name, slug, q, color, manufacturer, manufacturer_id, module_type_id, module_bay_template_id, module_bay_id. " +
			"Creating one needs name and slug."},
	{Name: "netbox_inventory_item", Group: "dcim", Path: "/api/dcim/inventory-items/", Title: "Inventory items",
		Description: "Inventory items inside devices (parts, licences, optics; nested). Filters: name, q, device, device_id, site_id, manufacturer, role, serial, asset_tag, part_id, status, discovered, parent_id, tag. " +
			"Creating one needs device id and name."},
	{Name: "netbox_mac_address", Group: "dcim", Path: "/api/dcim/mac-addresses/", Title: "MAC addresses",
		Description: "MAC addresses, assigned to device or VM interfaces. Filters: mac_address, q, device, device_id, virtual_machine, virtual_machine_id, interface_id, vminterface_id, assigned, primary, tag. " +
			"To find which interface has a MAC, list with mac_address and read assigned_object. is_primary is read-only; " +
			"make a MAC primary by setting the interface's mac_address or primary_mac_address."},
	{Name: "netbox_virtual_chassis", Group: "dcim", Path: "/api/dcim/virtual-chassis/", Title: "Virtual chassis",
		Description: "Virtual chassis (switch stacks); member devices carry virtual_chassis and vc_position. Filters: name, domain, q, site_id, master_id, tenant, tag."},
	{Name: "netbox_mac_block", Group: "dcim", Path: "/api/dcim/mac-blocks/", Title: "MAC blocks", Since: 8,
		Description: "Blocks of MAC addresses (NetBox 4.8+), like prefixes for MACs. Filters: name, q, prefix, prefix_length, contains (a MAC), enforce_unique, tag. " +
			"For free addresses in a block use netbox_available with kind mac; to allocate one, netbox_available_write."},
	{Name: "netbox_cooling_source", Group: "dcim", Path: "/api/dcim/cooling-sources/", Title: "Cooling sources",
		Description: "Facility cooling plant (chillers, cooling towers, dry coolers, facility water) at a site or location. Filters: name, q, site, site_id, location, location_id, region, site_group, type, status, fluid_type, tag."},
	{Name: "netbox_cooling_feed", Group: "dcim", Path: "/api/dcim/cooling-feeds/", Title: "Cooling feeds",
		Description: "Coolant loops from a cooling source to a rack. Filters: name, q, site, site_id, cooling_source_id, rack_id, status, max_flow_unit, tag."},
	{Name: "netbox_cooling_intake", Group: "dcim", Path: "/api/dcim/cooling-intakes/", Title: "Cooling intakes",
		Description: "Coolant intakes on devices (cold plates, a CDU's facility water inlet); each may name the upstream outflow. Filters: device, device_id, name, q, type, cooling_outflow_id, tag."},
	{Name: "netbox_cooling_outflow", Group: "dcim", Path: "/api/dcim/cooling-outflows/", Title: "Cooling outflows",
		Description: "Coolant outlets on CDUs and manifolds that supply downstream intakes. Filters: device, device_id, name, q, type, cooling_intake_id, tag."},

	// circuits
	{Name: "netbox_provider", Group: "circuits", Path: "/api/circuits/providers/", Title: "Circuit providers",
		Description: "Circuit providers (ISPs, carriers). Filters: name, slug, q, asn, site_id, tag. get includes asns; on NetBox 4.8 a list returns none unless you pass include asns.",
		GetQuery:    "include=asns"},
	{Name: "netbox_provider_account", Group: "circuits", Path: "/api/circuits/provider-accounts/", Title: "Provider accounts",
		Description: "Accounts held with a provider. Filters: name, account, q, provider, provider_id, tag. Creating one needs provider id and account."},
	{Name: "netbox_circuit_type", Group: "circuits", Path: "/api/circuits/circuit-types/", Title: "Circuit types",
		Description: "Circuit types (internet, MPLS, dark fibre...). Filters: name, slug, q, color, tag."},
	{Name: "netbox_circuit", Group: "circuits", Path: "/api/circuits/circuits/", Title: "Circuits",
		Description: "Provider circuits (WAN/internet links). Filters: cid, q, provider, provider_id, type, type_id, status, site_id, location_id, tenant, install_date, tag. " +
			"Creating a circuit needs cid, provider and type ids. Where it lands is in its A/Z terminations (netbox_circuit_termination)."},
	{Name: "netbox_circuit_termination", Group: "circuits", Path: "/api/circuits/circuit-terminations/", Title: "Circuit terminations",
		Description: "The A and Z ends of circuits. Filters: circuit_id, term_side (A|Z), q, site_id, location_id, provider_id, provider_network_id, xconnect_id, cabled, tag. " +
			"termination_type/termination_id point at a site, location, region, site group or provider network."},

	// tenancy
	{Name: "netbox_tenant", Group: "tenancy", Path: "/api/tenancy/tenants/", Title: "Tenants",
		Description: "Tenants (customers or departments that own objects). Filters: name, slug, q, group, tag."},
	{Name: "netbox_contact", Group: "tenancy", Path: "/api/tenancy/contacts/", Title: "Contacts",
		Description: "People and teams to call about an object. Filters: name, q, title, email, phone, group, group_id, tag. " +
			"Who is responsible for a given object is in netbox_contact_assignment."},
	{Name: "netbox_contact_assignment", Group: "tenancy", Path: "/api/tenancy/contact-assignments/", Title: "Contact assignments",
		Description: "Links a contact, in a role, to any object. Filters: object_type (e.g. dcim.site), object_id, contact_id, role, role_id, priority, q, tag. " +
			"Create needs object_type, object_id, contact and role ids; list roles via netbox_api /api/tenancy/contact-roles/."},

	// virtualization
	{Name: "netbox_virtual_machine", Group: "virtualization", Path: "/api/virtualization/virtual-machines/", Title: "Virtual machines",
		Description: "Virtual machines. Filters: name, q, cluster_id, site_id, role, platform, virtual_machine_type, virtual_machine_type_id, status, primary_ip4, tenant, tag. " +
			"get leaves out config_context; read it with netbox_api GET /api/virtualization/virtual-machines/<id>/?fields=config_context.",
		GetQuery: "omit=config_context"},
	{Name: "netbox_virtual_machine_type", Group: "virtualization", Path: "/api/virtualization/virtual-machine-types/", Title: "Virtual machine types",
		Description: "Virtual machine types (sizing templates: default_platform, default_vcpus, default_memory). Filters: name, slug, q, default_platform, default_platform_id, default_vcpus, default_memory, tag."},
	{Name: "netbox_vm_interface", Group: "virtualization", Path: "/api/virtualization/interfaces/", Title: "VM interfaces",
		Description: "Interfaces on virtual machines. Filters: virtual_machine, virtual_machine_id, name, q, enabled, mac_address, vlan_id, tag. " +
			"Set the primary MAC in the same create/update with mac_address (a MAC string; created if new, null clears) or primary_mac_address (an existing MAC id)."},

	// extras
	{Name: "netbox_journal_entry", Group: "extras", Path: "/api/extras/journal-entries/", Title: "Journal entries",
		Description: "Free-text journal notes attached to any object: why something changed, maintenance notes. Filters: assigned_object_type (e.g. dcim.device), assigned_object_id, kind, created_by, created_after, tag. " +
			"Create needs assigned_object_type, assigned_object_id, comments (markdown) and optional kind (info|success|warning|danger)."},
	{Name: "netbox_tag", Group: "extras", Path: "/api/extras/tags/", Title: "Tags",
		Description: "Tags that can be applied to objects. Filters: name, slug, q, color, for_object_type_id. Objects reference tags by id or name; the tag must exist first."},
	{Name: "netbox_object_change", Group: "extras", Path: "/api/core/object-changes/", Title: "Changelog", ReadOnly: true,
		Description: "The NetBox changelog: who changed what, when, and why (message). Filters: user, user_name, request_id, action (create|update|delete), changed_object_type (e.g. ipam.prefix), changed_object_id, time_after, time_before, q. " +
			"Every write through this server returns a request_id to look up here."},
	{Name: "netbox_custom_field", Group: "extras", Path: "/api/extras/custom-fields/", Title: "Custom field definitions", ReadOnly: true,
		Description: "Definitions of custom fields: name, type, which object types they apply to, choices and validation. Filters: name, q, type, object_type (e.g. dcim.device), required. " +
			"Look these up before writing custom_fields on an object; unknown names are rejected. " +
			"Since NetBox 4.7, select/multiselect values read back as {value, label} objects, but writes take the raw value."},
	{Name: "netbox_job", Group: "extras", Path: "/api/core/jobs/", Title: "Background jobs", ReadOnly: true,
		Description: "NetBox background jobs: bulk writes run with background, scripts, data syncs. Filters: q, name, status (pending|scheduled|running|completed|errored|failed), user, object_type, object_id, created__after, completed__after, " +
			"source and is_system (NetBox 4.8+). get shows status, error and data (what the synchronous request would have returned).",
		Newer: map[string]int{"source": 8, "is_system": 8, "access": 8}},

	// vpn
	{Name: "netbox_l2vpn", Group: "vpn", Path: "/api/vpn/l2vpns/", Title: "L2VPNs",
		Description: "Layer 2 VPNs (VPLS, VXLAN, EVPN, pseudowires...). Filters: name, slug, q, identifier, type, status, tenant, import_target, export_target, tag. " +
			"Creating one needs name, slug and type."},
	{Name: "netbox_l2vpn_termination", Group: "vpn", Path: "/api/vpn/l2vpn-terminations/", Title: "L2VPN terminations",
		Description: "Where an L2VPN ends: an interface, VM interface or VLAN, or an IP address (NetBox 4.8+, the far end of a pseudowire). " +
			"Filters: l2vpn, l2vpn_id, device, device_id, virtual_machine_id, interface_id, vminterface_id, vlan_id, vlan_vid, site_id, assigned_object_type, ipaddress_id (4.8+), tag. " +
			"Create needs l2vpn id, assigned_object_type (e.g. dcim.interface) and assigned_object_id.",
		Newer: map[string]int{"ipaddress": 8, "ipaddress_id": 8}},
	{Name: "netbox_tunnel", Group: "vpn", Path: "/api/vpn/tunnels/", Title: "Tunnels",
		Description: "Tunnels (IPsec, GRE, WireGuard...). Filters: name, q, status, group, group_id, encapsulation, ipsec_profile, ipsec_profile_id, tunnel_id, tenant, tag. " +
			"Creating one needs name, status and encapsulation."},
	{Name: "netbox_tunnel_termination", Group: "vpn", Path: "/api/vpn/tunnel-terminations/", Title: "Tunnel terminations",
		Description: "Tunnel endpoints on interfaces or VM interfaces. Filters: tunnel, tunnel_id, role (peer|hub|spoke), termination_type, interface_id, vminterface_id, outside_ip_id, q, tag. " +
			"Create needs tunnel id, role, termination_type (e.g. dcim.interface) and termination_id."},
}
