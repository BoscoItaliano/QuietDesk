# Mac remote applications

An ordinary authenticated desktop viewer and a Mac host negotiate capability 25
and session permissions (2). Message 78 uses JSON over the ordered control
connection. Neither end sends it on a legacy connection. Selecting an app
changes the captured source within this desktop session. The existing desktop
grant is still required. The host separately controls availability and launch.

## Viewer requests

Each request carries an operation and a UUID id. The limit is 4096 bytes.

* list asks for a fresh catalog. dismiss cancels previews for the matching list id.
* select refers to the current catalog by applicationID and optionally windowID.
  Omitting windowID selects all eligible windows of that app on the chosen screen.
  The optional boolean activate requests focus. False or absent leaves the
  foreground application alone. An entry with no windows is a host-registered
  launch target. Both activation and launch require activate set to true and
  host control permission. A viewer cannot supply a path or arguments.
* desktop explicitly requests a return to full display capture.

## Host replies

The envelope is limited to 192 KiB. Labels contain 1 to 256 UTF-8 bytes and
exclude control characters. The catalog and its images stay in session memory.

* catalog echoes the list id. Its applications array holds up to 96 entries.
  An entry has an opaque UUID id, name, 32 lowercase hex characters in key for
  favorites, and windows containing UUID id and title. IDs are distinct across
  one catalog, with at most 192 windows in total. Refresh replaces the catalog.
* thumbnail carries the list id, windowID and base64 jpeg of up to 24 KiB.
  Ignore images that no longer match the current catalog. Verify dimensions
  before rendering.
* state echoes a select or desktop id. A selection has a UUID epoch, name,
  optional windowTitle, and a focused boolean. Only a matching desktop reply
  may omit selection. An unsolicited state has no id and updates an active
  application source. A new source or changed geometry receives a fresh epoch.
  Display state 37 still carries the actual video dimensions and canvas binding.
* failure echoes the request id and carries a bounded error. Keep the previous
  selection if capture has not changed. If a selected source disappears or the
  host cannot maintain its scope, terminate without restoring the desktop.

While a selection is active, input messages carry applicationEpoch. The host
requires an exact match, including the absence of the field on the desktop.
A matching epoch grants no permissions. The ordinary input gate, current
target ownership, focus and the hit-tested window must still permit delivery.
