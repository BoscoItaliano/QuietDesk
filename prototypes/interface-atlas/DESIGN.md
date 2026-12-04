# QuietDesk interface atlas

Open `index.html` from a file browser to review the platform library. Open `coverage.html` to search user-visible capabilities, jump to a screen or form, and identify the repository source that owns it. Run `python3 prototypes/interface-atlas/export.py` from the repository root to produce individually portable HTML pages and the review ZIP in `outputs/`. Each page carries its images, styles and scripts. Gallery navigation between pages requires the files to be together.

## Visual directions

The reference material is GetDesign’s public analysis. The names, artwork, layouts and product control groupings in this atlas belong to the QuietDesk proposal.

| Direction | Application | GetDesign reference |
| --- | --- | --- |
| Paper studio | Paper and sage surfaces, forest-green actions, editorial titles, generous spacing and a photographic desktop. Subordinate device IDs, statuses and transport names use a compact secondary style. | [Oura](https://getdesign.md/oura/design-md) |
| Blueprint console | Blue actions, light-gray work surfaces, stricter corners and a denser rhythm emphasize forms and comparisons. | [IBM](https://getdesign.md/ibm/design-md) |
| Night workspace | Ink-gray surfaces, fine separators, light text and a pale-green focus color keep the remote image prominent. | [Raycast](https://getdesign.md/raycast/design-md) |

Share the visual vocabulary and state terminology across clients. Preserve each platform’s navigation, available roles and consent model. The selector belongs to the design review interface. Gallery thumbnails show the paper direction.

## Interaction model

| Entry | Primary workspace and boundaries |
| --- | --- |
| macOS | Device workbench, viewer window, host controls, file center, account, routes and diagnostics. Only the dedicated host approval flow enables an incoming capability. Viewer inactivity, reconnect and managed lock hide or suspend input as appropriate. |
| Windows | Native workbench, outbound and inbound sessions, file and network tools, ordinary versus managed deployment. Guest assistance has a separate entry. |
| Linux | Viewer and persistent host controls reflect X11 or Wayland and portal availability. Shell-owned account and pairing actions retain their command-line context. |
| iPhone and iPad | A compact destination stack and a tablet sidebar share device semantics. Receiving a screen broadcast is a viewing flow. Starting an iOS broadcast still involves the system ReplayKit action. |
| Android phone and tablet | Session controls follow touch geometry and orientation. Host capture requires MediaProjection and sending input has a separate accessibility requirement. |
| Web | Personal, organization and platform users enter distinct workspaces. Trusted-browser pairing, read-only large-screen viewing and the loopback test fixture each have a separate entry. |
| Temporary assistance | The technician and guest have separate responsibilities. The local guest reviews the identity and scope. Single-window sessions remain view-only. |
| Services and helpers | Account kernel, managed services, tailnet, relay, media protocol and the update helper contribute states or capabilities to the corresponding client or console. The index points to the visible feature owner. |

All identities, files, approval events, plots, network states and session frames in the previews are local fixtures. A reset or reload can restore a sample. No connection, system credential, clipboard, recording or account service is needed. Some secondary forms illustrate a review step and its response. The searchable entries describe screens and related operations.

## Artwork

The built-in ImageGen tool generated the studio photograph in `media/studio.webp` and the remote wallpaper in `media/paper.webp`. The gallery previews are captures of the local HTML pages.

**Studio photograph prompt**

A premium editorial product photograph, landscape 3:2. Architectural tabletop still life of a thin silver open laptop in foreground left-center, a black-framed desktop display on an aluminum stand behind to the right, and a small vertical smartphone on a minimal cradle at front right. Screens show the same tranquil abstract macro photograph of ridgelines made of sculpted folded olive-green, forest-green and pale chartreuse paper, no text or icons or UI. Soft sage-grey seamless studio, stone tabletop and two offset rectangular pale sandstone risers, diagonal afternoon sunlight casting architectural shadows. Shot on medium format, calm art direction for a Swiss design magazine, three-quarter front angle looking slightly down. Beautiful subtle brushed metal and stone texture, restrained and photoreal, all devices fully inside composition, clean silhouettes. No branding, no watermarks, no text, no people, no cables, no plants.

**Remote wallpaper prompt**

A full bleed abstract editorial desktop wallpaper, horizontal landscape 16:9. Macro studio photograph of a tactile sculpture of broad overlapping matte paper ribbons, sage olive green, warm parchment, deep forest green and softly lit celery yellow. Five sweeping ridges sweeping diagonally upwards from lower left to upper right, photographed grazing the edge of the paper so the layers resemble minimalist hills and cast beautifully subtle elongated shadows. Small surface fibers in thick art paper, a soft studio ambient glow. The entire composition is the abstract paper artwork. No text, no device, no monitor, no typography, no symbols, no logos.
