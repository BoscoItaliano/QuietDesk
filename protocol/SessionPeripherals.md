# Session peripherals

These capabilities are advertised by the native macOS desktop app. They use the
authenticated desktop control connection and require negotiated session permissions.
Organization and desktop-only scoped sessions do not advertise these capabilities.
Windows, Linux, iOS, Android, browser sharing, and the Mac Assist helper currently
do not advertise either capability. Older peers continue their existing session.

## Camera

Capability 12 uses message 64 for JSON control (`action`, `id`) and message 65
for one frame (16 UUID bytes followed by JPEG). The host sends `started` only
after its local device picker and confirmation. The viewer sends `ready` to
allow the next frame. JPEG is limited to 96 KiB and 640 pixels per side, at up
to five frames per second. The track contains video only. Each start uses a
different UUID. `stopped` may come from either peer, and `failed` closes a
failed track. With no progress for four seconds either side ends the track.
