# Read-only presentation

A macOS host starts a presentation explicitly and chooses a display. The host
admits up to four authenticated desktop connections and confirms each one
locally before starting its capture. The corresponding connections have no
input holder. Regular desktop sharing keeps its existing three-seat policy.

The optional Hello boolean `presentationV1` identifies the read-only
presentation to viewers before media starts. Viewers without presentation
support can receive the read-only video using their existing desktop route.
The host only exchanges message 76 after negotiating capability 21.

Message 76 carries a JSON `PresentationSignal` of up to 128 bytes:

```json
{"room":"E092076C-80E8-48D2-B829-6ECA04EEAAC4","participant":"8879C679-A208-4B9D-A00F-E4DC640AD821","raised":false}
```

The host sends this state after negotiating the capability. The participant ID
identifies the host's authenticated connection. A viewer may propose a new
raised state on that connection. The host checks both IDs against current
membership and echoes accepted changes. IDs from retired memberships cannot
modify a new presentation. Host and viewer close the existing connection to
remove or leave a presentation.

The existing permissions and collaboration contracts govern annotation and
pairwise push-to-talk. RWP-71 reverse sharing has its own bilateral approval
and is displayed to the host alone. The host pauses outgoing presentation
video while that reverse-share window is visible. The presentation does not
advertise system audio, host camera, remote input or remote display switching.
