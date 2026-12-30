'use strict'

const assert = require('node:assert/strict')
const { createHash } = require('node:crypto')
const { mkdtemp, writeFile, unlink, rmdir } = require('node:fs/promises')
const { tmpdir } = require('node:os')
const { join } = require('node:path')
const { test } = require('node:test')
const { stage, publish } = require('./release.cjs')

const repo = { owner: 'owner', repo: 'codex-router' }
const build = { repo, sha: 'a'.repeat(40) }
const scan = { repo, sha: 'b'.repeat(40) }
const tag = 'v1.0.0'

function hash(data) {
  return createHash('sha256').update(data).digest('hex')
}

async function fixture(t) {
  const directory = await mkdtemp(join(tmpdir(), 'router-release-'))
  const binary = Buffer.from('Windows x64 fixture')
  const files = new Map([
    ['codex-router.exe', binary],
    ['SHA256SUMS', hash(binary) + ' *codex-router.exe\n'],
    ['codex-router-linux-amd64', Buffer.from('local build')],
    ['codex-router-darwin-arm64', Buffer.from('local build')],
  ])
  t.after(async () => {
    for (const name of files.keys()) await unlink(join(directory, name))
    await rmdir(directory)
  })
  for (const [name, data] of files) await writeFile(join(directory, name), data)

  const state = { directory, head: build.sha, drafts: [], assets: [], tags: new Map(), errors: [] }
  const missing = () => { throw Object.assign(new Error('Not found'), { status: 404 }) }
  const git = {
    async getRef({ ref }) {
      const sha = ref === 'heads/main' ? state.head : state.tags.get(ref)
      if (!sha) missing()
      return { data: { object: { type: 'commit', sha } } }
    },
    async createRef({ ref, sha }) {
      assert.deepEqual(state.assets.map(asset => asset.name), ['codex-router.exe', 'SHA256SUMS'])
      state.tags.set(ref.slice('refs/'.length), sha)
    },
  }
  const repos = {
    async listReleases() { return state.drafts },
    async createRelease(fields) {
      const draft = { ...fields, id: 1, author: { login: 'github-actions[bot]' } }
      state.drafts.push(draft)
      return { data: draft }
    },
    async uploadReleaseAsset({ name, data }) {
      const asset = { name, size: data.length, state: 'uploaded', digest: 'sha256:' + hash(data) }
      state.assets.push(asset)
      return { data: asset }
    },
    async listReleaseAssets() { return state.assets },
    async getContent({ path, ref }) {
      assert.equal(path, '.github/release/v1.0.0.md')
      assert.equal(ref, 'main')
      if (state.notes === undefined) missing()
      return { data: { type: 'file', encoding: 'base64', content: Buffer.from(state.notes).toString('base64') } }
    },
    async updateRelease({ release_id, body, draft }) {
      assert.equal(release_id, 1)
      Object.assign(state.drafts[0], { body, draft })
    },
  }
  state.github = { rest: { git, repos }, paginate: (method, args) => method(args) }
  state.core = { notice() {}, error: message => state.errors.push(message) }
  return state
}

test('stage assets before tagging, then publish once a later main commit supplies notes', async t => {
  const state = await fixture(t)
  await stage(state.github, build, tag, state.directory)
  assert.equal(state.tags.get('tags/' + tag), build.sha)
  await assert.rejects(stage(state.github, build, tag, state.directory), /already exists/)
  await publish(state.github, build, state.core, tag)
  assert.equal(state.drafts[0].draft, true)
  state.notes = '  \n'
  await publish(state.github, scan, state.core)
  assert.equal(state.drafts[0].draft, true)
  state.notes = '# Codex Router\n\nRelease notes.\n'
  await publish(state.github, scan, state.core)
  assert.equal(state.drafts[0].draft, false)
  assert.equal(state.drafts[0].body, state.notes)
  state.github.rest.repos.getContent = async () => assert.fail('A published release must not check notes again.')
  await publish(state.github, scan, state.core)
  assert.equal(state.drafts[0].body, '# Codex Router\n\nRelease notes.\n')
})

test('a completed build checks only its tag and publishes immediately if the note exists', async t => {
  const state = await fixture(t)
  await stage(state.github, build, tag, state.directory)
  state.drafts.push({ ...state.drafts[0], tag_name: 'v0.9.0', id: 2 })
  state.tags.set('tags/v0.9.0', build.sha)
  state.notes = 'Ready'
  await publish(state.github, build, state.core, tag)
  assert.equal(state.drafts[0].draft, false)
  assert.equal(state.drafts[1].draft, true)
  assert.deepEqual(state.errors, [])
})

test('invalid versions and stale builds cannot create drafts or tags', async t => {
  const state = await fixture(t)
  await assert.rejects(stage(state.github, build, 'v1.2', state.directory), /Invalid release version/)
  state.head = scan.sha
  await assert.rejects(stage(state.github, build, tag, state.directory), /main changed/)
  assert.equal(state.drafts.length, 0)
  assert.equal(state.tags.size, 0)
})

test('a bad upload leaves an untagged draft that cannot be published', async t => {
  const state = await fixture(t)
  const repos = state.github.rest.repos
  const upload = repos.uploadReleaseAsset
  repos.uploadReleaseAsset = async args => {
    const result = await upload(args)
    result.data.digest = 'sha256:' + '0'.repeat(64)
    return result
  }
  await assert.rejects(stage(state.github, build, tag, state.directory), /Upload verification failed/)
  assert.equal(state.tags.size, 0)
  state.notes = 'Ready'
  await publish(state.github, scan, state.core)
  assert.equal(state.drafts[0].draft, true)
})

test('a moved tag, missing binary or changed digest blocks publication', async t => {
  const state = await fixture(t)
  await stage(state.github, build, tag, state.directory)
  state.notes = 'Ready'
  state.tags.set('tags/' + tag, scan.sha)
  await assert.rejects(publish(state.github, scan, state.core))
  assert.match(state.errors.at(-1), /tested commit/)
  state.tags.set('tags/' + tag, build.sha)
  const binary = state.assets.shift()
  await assert.rejects(publish(state.github, scan, state.core))
  assert.match(state.errors.at(-1), /only codex-router.exe and SHA256SUMS/)
  binary.digest = 'sha256:' + '0'.repeat(64)
  state.assets.push(binary)
  await assert.rejects(publish(state.github, scan, state.core))
  assert.match(state.errors.at(-1), /does not match/)
  assert.equal(state.drafts[0].draft, true)
})

test('unrelated drafts stay private', async t => {
  const state = await fixture(t)
  await stage(state.github, build, tag, state.directory)
  state.notes = 'Ready'
  state.drafts[0].author.login = 'owner'
  await publish(state.github, scan, state.core)
  assert.equal(state.drafts[0].draft, true)
})
