import { cp, mkdir } from 'node:fs/promises'

const root = new URL('../', import.meta.url)
const vendor = new URL('public/vendor/monaco/', root)
await mkdir(vendor, { recursive: true })
await cp(new URL('node_modules/monaco-editor/min/vs/', root), new URL('vs/', vendor), { recursive: true })
await cp(new URL('node_modules/monaco-editor/LICENSE', root), new URL('LICENSE', vendor))
