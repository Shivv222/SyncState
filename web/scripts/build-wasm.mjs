// Compiles the Go merge engine (server/cmd/wasm) to web/public/engine.wasm
// and copies Go's wasm_exec.js loader next to it. Cross-platform.
import { execFileSync } from 'node:child_process'
import { copyFileSync } from 'node:fs'
import { join, resolve } from 'node:path'

const server = resolve(import.meta.dirname, '../../server')
const pub = resolve(import.meta.dirname, '../public')
execFileSync('go', ['build', '-trimpath', '-ldflags=-s -w', '-o', join(pub, 'engine.wasm'), './cmd/wasm'], {
  cwd: server,
  stdio: 'inherit',
  env: { ...process.env, GOOS: 'js', GOARCH: 'wasm' },
})
const goroot = execFileSync('go', ['env', 'GOROOT'], { encoding: 'utf8' }).trim()
copyFileSync(join(goroot, 'lib', 'wasm', 'wasm_exec.js'), join(pub, 'wasm_exec.js'))
console.log('engine.wasm + wasm_exec.js → web/public')
