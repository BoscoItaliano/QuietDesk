# Connecting QuietDesk over Tailscale

QuietDesk can join a tailnet as an embedded device. Both computers only need QuietDesk installed. The feature is opt-in. Regular LAN connections work without a Tailscale account.

1. On both computers, open Tailscale in QuietDesk settings and sign in to at least one common network. If the network requires device approval, wait for your administrator to approve each QuietDesk node.
2. On the host, start QuietDesk sharing. The Tailscale settings show an IPv4 address for each online node and the shared port. Give the controller an address from a common network, the port and the QuietDesk pairing code.
3. On the controller, enter the host’s address as `tailscale:100.x.x.x`, replacing the example with its actual address. On macOS you can also select the built-in Tailscale option and enter just the IP. Use the host’s QuietDesk port (default `5908`) and pairing code. The network’s access policy must allow TCP on this port for the session and UDP for datagram media.

## Official Tailscale and Headscale on macOS

The official Tailscale and self-hosted Headscale panels have separate sign-in, disable and sign-out controls. Both nodes can stay online and publish the same QuietDesk sharing port. A node that is waiting for sign-in or approval starts sharing automatically once it comes online.

To configure Headscale, enter the control server’s HTTPS URL in the self-hosted panel, save it and sign in. The URL can include a port and path. Credentials, query parameters and fragments are disallowed. Changing or clearing this URL affects the self-hosted node only. Set the DERP map on the Headscale server to publish custom DERP regions to the embedded nodes.

QuietDesk looks up the entered IPv4 address in both enabled networks. If it finds a peer in only one, it connects through that network. If both networks know the same address, a valid saved preference or a pasted `headscale:100.x.x.x` hint takes priority. Otherwise an online peer takes priority, with official Tailscale first when both peers have the same online status. If the first network fails before the desktop or port mapping handshake completes, QuietDesk closes that bridge and tries the other network once. A successful handshake records the confirmed network alongside the canonical `tailscale:` address.

## Connection path

The active node reports **P2P 直连** for a direct path or **DERP 中继** for a relay, with a region when available, such as **DERP 中继 (hkg)**. The label appears after Tailscale identifies a path. DERP can limit video throughput. The separate TCP/UDP indicators describe QuietDesk’s application transport. Either transport can traverse DERP. [Tailscale connection types](https://tailscale.com/docs/reference/connection-types)

The official node retains its existing `wg-port` in the Tailscale state directory. Each custom server keeps its enrollment and its own `wg-port` in a `control-<sha256>` subdirectory. QuietDesk reuses each local WireGuard UDP port when available and automatically persists a replacement if it is occupied. Desktop sessions still use the sharing port shown on the host.

## Troubleshooting

If the target cannot be found, check that both QuietDesk nodes have joined the intended tailnet and that its access policy permits the connection. Use the address displayed by QuietDesk. A separately installed system Tailscale client has its own node identity and address. If authentication fails after connecting, check the QuietDesk pairing code on the sharing computer.

Stopping sharing closes the published QuietDesk port. Quitting QuietDesk stops its embedded nodes. Enabled nodes restore each private state from the current user’s application data on launch. Use **停用** to keep an enrollment for later or **退出账号** to sign out. Tailnet membership and the QuietDesk pairing credential are separate.
