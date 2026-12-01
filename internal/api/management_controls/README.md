# Management filter controls

Real Astryx 0.7.16 components are built offline with the committed lockfile. Run `npm ci` and `npm run build` here after changing controls. The Go server embeds `dist/controls.js` and `dist/controls.css`; it needs no Node or CDN at runtime.

The native management React tree owns a host div, query state and request transport. `window.CPAMCAstryx.mountFilters(div, props)` mounts an isolated root and returns its cleanup. Only plain data and callbacks cross this boundary, never React components or hooks.

User Typeahead searches the server's complete historical scope. The source discards stale results, shows the first 50 with the total, and preserves the separately supplied selected user outside that page. Scope validation belongs to the host.

Official reset, component CSS and neutral theme are scoped to `.ax-management-controls` in package layer order. Root tokens move to the island root; only generated property registrations and keyframes are global. Keep the host in safe div ancestry. Browsers need CSS `@scope`, `light-dark()` and native Popover.

The theme bridge uses the package-exported, internally annotated `ThemeContext`; pin this version and recheck the bridge on upgrades. It never changes native HTML theme preferences. Dark/white/parchment map to dark/light/light. Last-root cleanup removes theme and media observers.

Official source: https://github.com/meta/astryx . Preserve MIT notices when rebuilding.
