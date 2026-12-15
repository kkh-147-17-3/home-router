import { test } from 'node:test'
import assert from 'node:assert/strict'
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { buildWeb } from './build.mjs'

test('reuse verified assets only for unchanged frontend inputs', (t) => {
  const root = mkdtempSync(join(tmpdir(), 'router-ui-'))
  t.after(() => rmSync(root, { recursive: true, force: true }))
  const write = (name, contents) => writeFileSync(join(root, name), contents)
  for (const dir of ['src', 'dist', 'node_modules']) mkdirSync(join(root, dir))
  let builds = 0
  const run = (force = false) =>
    buildWeb(root, force, () => {
      builds++
      write('dist/index.html', 'index')
      write('dist/bundle.js', 'bundle' + builds)
    })
  run()
  write('embed.go', 'backend')
  write('node_modules/dep', 'ignored')
  write('tsconfig.tsbuildinfo', 'ignored')
  run()
  assert.equal(builds, 1)
  for (const file of ['src/new file.ts', 'package-lock.json', 'vite.config.ts', '.env.production']) {
    const before = builds
    write(file, 'initial')
    run()
    write(file, 'changed')
    run()
    rmSync(join(root, file))
    run()
    assert.equal(builds, before + 3)
  }
  write('dist/bundle.js', 'tampered')
  run()
  rmSync(join(root, 'dist/bundle.js'))
  run()
  run(true)
  assert.equal(builds, 16)
  write('src/app.ts', 'failing')
  assert.throws(
    () =>
      buildWeb(root, false, () => {
        throw new Error('compile failed')
      }),
    /compile failed/
  )
  run()
  run()
  assert.equal(builds, 17)
})
