import { defineConfig, type Connect, type Plugin } from 'vite'
import { svelte } from '@sveltejs/vite-plugin-svelte'

// Without the Go service there is only the read-only replay example. Saying so
// here lets the page treat a missing /api/workspace as an error.
const standalone: Connect.NextHandleFunction = (_, res) => {
  res.setHeader('Content-Type', 'application/json')
  res.end(JSON.stringify({ mode: 'replay', amendment: true, unavailable: [] }))
}
const workspace: Plugin = {
  name: 'ripple-standalone-workspace',
  configureServer(server) { server.middlewares.use('/api/workspace', standalone) },
  configurePreviewServer(server) { server.middlewares.use('/api/workspace', standalone) },
}

export default defineConfig({
  plugins: [svelte(), workspace],
  server: { fs: { allow: ['.', '../testdata'] } },
})
