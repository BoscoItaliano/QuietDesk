# QuietDesk interface design — IBM reference

The only visual specification for this revision is the IBM DESIGN.md published by GetDesign. Its public preview provides the source of comparison for typography, buttons, inputs, tabs and responsive grid behavior. The local design comparison page links the source and QuietDesk screens side by side. [GetDesign specification](https://getdesign.md/ibm/design-md) · [GetDesign component preview](https://getdesign.md/design-md/ibm/preview) · [Published design file](https://github.com/VoltAgent/awesome-design-md/blob/main/design-md/ibm/DESIGN.md)

The SHA-256 of the retrieved design file used for the revision was `46f6fd65b5e7524fed1133b9b3c0dd619f9a0f145fbb2b87f3675c701a88f3bd`.

## Review surfaces

Open `index.html` for the fifteen product entries, `coverage.html` to jump to a specific operation and its source owner, or `reference.html` to compare a prototype with the public design reference.

| Surface | Application of the design |
| --- | --- |
| Desktop clients | Device rows, a connection form and session actions establish the operating workflow. The Linux desktop exposes its sharing backend and shell entry points. |
| Mobile clients | The phone starts inside the product. Tablet layouts place device selection alongside the selected device or connection form. The Android host distinguishes capture from input permission. |
| Web workspaces | People, devices, approvals and service desk work sit in role-specific object tables. A focusable search field and the active tab establish the working context. |
| Browser and TV | Pairing and fingerprint review precede the remote canvas. The large-screen viewing flow supports remote-control focus navigation. |
| Assistance | Host identity, sharing scope and termination stay visible at the relevant approval stage. Each platform keeps its own window selection and permission rules. |

The shared layer contains a single set of reference colors. Neutral white and gray surfaces carry content. Blue-60 is the main action color. Controls have square edges with gray dividers. The gallery adapts from 16 columns to eight and then four. Product screens apply the spacing to their own task and form widths. Synthetic account, device, session, authorization and transport states remain visibly identified as review data.

## Typography and export

The Latin text uses IBM Plex Sans Light, Regular and SemiBold distributed by IBM. The browser resolves Chinese glyphs through the system CJK sans-serif fallback. The WOFF2 files are stored in `fonts/` with the SIL Open Font License. [IBM Plex](https://github.com/IBM/plex/tree/master/packages/plex-sans/fonts/complete/woff2)

Run `python3 prototypes/interface-atlas/export.py` to build independent HTML files and their ZIP under `outputs/`. Fonts, their license, pictures, styles and scripts are embedded in each review file as needed. Navigation to another design uses its sibling HTML. Only explicit reference links leave the local package.

## Artwork

The catalog illustration is in `media/connection-mesh.webp`. It was produced with built-in ImageGen. Platform thumbnails are captures of the local interfaces.

**ImageGen prompt**

> A pristine editorial technology illustration for a design-system product catalog, high-end IBM engineering visual language. Landscape 4:3 composition on perfectly flat very pale ice-blue background. A large precision-drafted isometric pair of thin rectangular devices: a desktop monitor on its elegant small pedestal at back left, a smaller upright smartphone on the right foreground. Between them a taut flowing, broad coherent blue wire mesh surface, as if a single remote screen is passing between the two displays. Cloisonné-like intricate curved blue grid artwork inside the monitor, cleanly aligned with the flowing mesh. Sophisticated monochrome blueprint illustration made entirely from uniform hairline ink strokes in cobalt blue #0f62fe, occasional darker blue occluded edges, subtle very pale-blue screen fills, flat high-key field. Apparatus fills the frame, fully visible at the edges, pleasant technical beauty, no typography, no numbers, no interface, no branding, no arrows, no logos, no gradients in the background, no sparkle, no shadows, no cones or floating decorative objects. Crisp fine drafting, coherent perspective and ample clear margin, print quality.
