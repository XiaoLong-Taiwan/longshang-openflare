# Tunnel & Intranet Penetration Design

A tunnel belongs to a user's primary region or one of their subregions. The primary region includes all Edge nodes owned by that user that have an active tunnel listener. Subregions select nodes by region tag. OpenFlared initiates Noise sessions to those nodes, and site entry nodes reach them through the same user's Edge mesh. See [Migrate standalone tunnel relays](../deployment/relay.md) for existing installations.

## Traffic paths

```mermaid
flowchart LR
    Browser[Website visitor] -->|HTTPS or WebSocket| Entry[Site entry Edge]
    Entry -->|Same-user QUIC mesh| Ingress[Ingress Edge]
    L4[TCP or UDP client] -->|Public service port| Ingress
    Connector[Private OpenFlared connector] -->|Noise over TCP| Ingress
    Connector --> Origin[Private origin]
    Server[OpenFlare Server] -.->|Ingress config and routes| Entry
    Server -.->|Regional candidates and leases| Connector
```

An Edge node can forward directly to its local connector session. A remote entry node uses an authorized mesh path to the ingress Edge. Public TCP and UDP services listen on their assigned Edge ports. Connectors use the same Noise port for all services (`19944/TCP` by default). OpenFlared checks the destination against the tunnel's CIDR policy before forwarding.

## Control plane and connection selection

| Table | Responsibility |
| --- | --- |
| `of_tunnels` | Tunnel identity, owner, region, token, connection count, and destination policy |
| `of_tunnel_connectors` | Connector identity, version, heartbeat, and online lease |
| `of_tunnel_attachments` | Connector-to-Edge attachments, primary status, and verification |
| `of_tunnel_services` | TCP/UDP listener node, public port, and private destination |

1. The connector uses its tunnel token to obtain eligible listeners and service settings from Server.
2. It maintains the configured number of stable sessions and probes one candidate per round. Nodes hosting explicitly configured TCP/UDP services stay eligible for attachment.
3. It compares verified links every 60 seconds and switches when a standby is materially better. It uses a verified standby immediately if the primary fails.
4. The ingress Edge reports verified attachments by heartbeat. Server publishes only valid attachments in `tunnel-routing.v1`. Site entry prefers a local attachment, then ranks eligible remote attachments by primary status and observed latency.

The regional candidate list determines where a connector may attach. The live mesh determines which attachments the site entry node can reach. Subregions owned by the same user share the mesh.

## Updates and troubleshooting

Connectors receive updates over heartbeat and WebSocket. Install or update from the unified fork release tag as described in [Deploy OpenFlared](../deployment/openflared.md). Active TCP and WebSocket connections must reconnect after their ingress disconnects. New requests can use a remaining verified attachment.
