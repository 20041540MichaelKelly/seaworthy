# Findings: shop overlay

Written by hand, in Edgehound's format, from a real browser session on this branch.

### F-001: Shop overlay - a TV remote cannot press the button
- Case: EC-001 (charter CH-1)   Status: FAIL
- Env: tv/overlay.html, Chrome, 1920x1080
- Steps: 1. Open the overlay. 2. Press Down, Right, Down, Tab, Tab, then OK (Enter).
- Expected: "Send to my phone" takes focus and OK sends the link.
- Actual: focus stays on the page body and nothing is sent. With a mouse the button works.
- Repro rate: 2/2
- Suspected cause: the button is a div with a click handler, so it can never take focus (tv/overlay.html).
- Severity guess: S1
