import { createHash } from 'node:crypto'
import { execSync } from 'node:child_process'
import { existsSync, readFileSync, readdirSync, statSync, writeFileSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const stamp = '.build.sha256'
const excluded = new Set(['dist', 'node_modules', 'embed.go', stamp, 'build.test.mjs'])

// Hash paths as well as contents so renames and deletions invalidate the build.
function fingerprint(root, inputs) {
  const hash = createHash('sha256')
  if (inputs) {
    for (const key of Object.keys(process.env).sort()) {
      if (key.startsWith('VITE_') || key === 'NODE_ENV') {
        hash.update(JSON.stringify([key, process.env[key]]))
      }
    }
  }
  function visit(dir) {
    for (const name of readdirSync(join(root, dir)).sort()) {
      if (inputs && ((!dir && excluded.has(name)) || name.endsWith('.tsbuildinfo'))) continue
      const relative = join(dir, name)
      const path = join(root, relative)
      if (statSync(path).isDirectory()) {
        visit(relative)
      } else {
        hash.update(JSON.stringify(relative))
        hash.update(createHash('sha256').update(readFileSync(path)).digest())
      }
    }
  }
  visit('')
  return hash.digest('hex')
}

function outputHash(root) {
  const dist = join(root, 'dist')
  if (!existsSync(join(dist, 'index.html'))) return ''
  return fingerprint(dist, false)
}

export function buildWeb(root, force, compile) {
  const cache = join(root, stamp)
  const inputs = fingerprint(root, true)
  if (!force && existsSync(cache)) {
    const outputs = outputHash(root)
    if (outputs && readFileSync(cache, 'utf8') === inputs + ':' + outputs) {
      console.log('Web UI unchanged, reusing web/dist')
      return
    }
  }
  compile()
  const outputs = outputHash(root)
  if (!outputs || fingerprint(root, true) !== inputs) {
    throw new Error('Missing web/dist/index.html or frontend changed during build')
  }
  writeFileSync(cache, inputs + ':' + outputs)
}

if (resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const cwd = fileURLToPath(new URL('.', import.meta.url))
  buildWeb(cwd, process.argv.includes('--force'), () => {
    execSync('npm ci && npm run build', { cwd, stdio: 'inherit' })
  })
}
