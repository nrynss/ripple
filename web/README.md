# Ripple workspace

Use Node 24+ and run `npm ci`, then `npm run dev` for the local fixture UI.
The Vite server reads the sibling testdata directory. No Ripple service,
provider credentials or third party assets are required at runtime.

Run `npm run build` for a type-checked static build in dist.
For browser tests, run `npx playwright install chromium` once or set
`CHROMIUM_PATH` to a local Chromium executable, then run `npm test`.

Links use URL fragments so refresh works on static hosting. The UI
displays the synthetic answer key directly for this shell. It does
not run, approve or send anything.
