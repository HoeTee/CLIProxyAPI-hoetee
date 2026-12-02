# 0016. Render console branding with the document

## Status

Accepted. Recorded 2026-12-03.

## Context

The pinned console fetched login branding after React mounted. Its stock HTML and startup script set the browser title and favicon. The sidebar then changed them again and restored the stock values when it unmounted. This caused a visible change on slow connections and across authentication transitions. [ADR 0013](0013-serve-login-branding-before-authentication.md) defines the existing settings and public read contracts.

## Decision

Render the pinned document's title, only favicon, and escaped branding snapshot from the same saved settings. The snapshot contains the console title and logo, login title and logo, and three artwork lines. The React login and sidebar read that snapshot on their first render. Login, route changes, and logout do not mutate the head.

The login title and logo inherit the corresponding console settings when blank, then use the built-in values. Show the configured artwork lines when any are present. With all three blank, use the resolved custom login title, then built-in artwork. Keep the sidebar's default title and logo for missing console settings. The browser tab uses the console settings first and the dedicated login settings second, with separate fallbacks for title and icon.

Keep Version Information as the settings editor. A successful save to the document's origin publishes the returned values to the current document. This updates the tab and the sidebar together. Write explicit empty login settings over existing values so inheritance survives a reload. The image data URL identifies the favicon by its contents, and the MIME type matches the validated image. Hash the rendered document for its ETag and require revalidation on repeat loads.

Keep the public branding read and both authenticated settings contracts. Apply the existing panel, management availability, and Home mode checks. A console opened from another origin keeps the brand of the document's server, even when the form connects to a separate management server. Custom management HTML outside the pinned adapter retains its own head and rendering.
