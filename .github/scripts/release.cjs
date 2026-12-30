'use strict'

const { createHash } = require('node:crypto')
const { readFile } = require('node:fs/promises')
const { join } = require('node:path')

const version = /^v(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)$/
const executable = 'codex-router.exe'
const manifest = 'SHA256SUMS'
const pending = 'Codex Router build awaiting release notes.'

function digest(data) {
  return 'sha256:' + createHash('sha256').update(data).digest('hex')
}

async function optional(request) {
  try {
    return (await request()).data
  } catch (error) {
    if (error.status !== 404) throw error
    return null
  }
}

async function releases(github, repo) {
  return github.paginate(github.rest.repos.listReleases, { ...repo, per_page: 100 })
}

async function tagRef(github, repo, tag) {
  return optional(() => github.rest.git.getRef({ ...repo, ref: 'tags/' + tag }))
}

// Reconstruct the checksum line from GitHub's executable digest.
function verifyAssets(assets) {
  const byName = new Map(assets.map(asset => [asset.name, asset]))
  if (assets.length !== 2 || !byName.has(executable) || !byName.has(manifest)) {
    throw new Error('Expected only codex-router.exe and SHA256SUMS.')
  }
  for (const asset of assets) {
    if (asset.state !== 'uploaded' || asset.size <= 0 || !/^sha256:[a-f0-9]{64}$/.test(asset.digest)) {
      throw new Error('Invalid upload or missing digest for ' + asset.name)
    }
  }
  const sums = byName.get(executable).digest.slice(7) + ' *' + executable + '\n'
  if (digest(sums) !== byName.get(manifest).digest) {
    throw new Error('SHA256SUMS does not match the uploaded executable.')
  }
}

async function stage(github, { repo, sha }, tag, directory = 'dist') {
  if (!version.test(tag)) throw new Error('Invalid release version.')
  if (await tagRef(github, repo, tag) || (await releases(github, repo)).some(r => r.tag_name === tag)) {
    throw new Error('The tag or release already exists: ' + tag)
  }
  const { data: head } = await github.rest.git.getRef({ ...repo, ref: 'heads/main' })
  if (head.object.sha !== sha) throw new Error('main changed during the build. Start a new run.')

  const files = await Promise.all([executable, manifest].map(async name => {
    const data = await readFile(join(directory, name))
    return { name, data, state: 'uploaded', size: data.length, digest: digest(data) }
  }))
  verifyAssets(files)
  const { data: draft } = await github.rest.repos.createRelease({
    ...repo, tag_name: tag, target_commitish: sha, name: tag, draft: true,
    body: pending, prerelease: false, generate_release_notes: false,
  })
  for (const file of files) {
    const { data: asset } = await github.rest.repos.uploadReleaseAsset({
      ...repo, release_id: draft.id, name: file.name, data: file.data,
      headers: { 'content-type': 'application/octet-stream', 'content-length': file.size },
    })
    if (asset.state !== 'uploaded' || asset.digest !== file.digest) {
      throw new Error('Upload verification failed for ' + file.name)
    }
  }
  await github.rest.git.createRef({ ...repo, ref: 'refs/tags/' + tag, sha })
}

async function publish(github, { repo }, core, requestedTag) {
  if (requestedTag && !version.test(requestedTag)) throw new Error('Invalid release version.')
  const failures = []
  for (const draft of await releases(github, repo)) {
    const tag = draft.tag_name
    if (requestedTag && tag !== requestedTag) continue
    if (!draft.draft || draft.prerelease || draft.author?.login !== 'github-actions[bot]' ||
        draft.body !== pending || !version.test(tag)) continue
    try {
      const ref = await tagRef(github, repo, tag)
      if (!ref) continue
      if (ref.object.type !== 'commit' || ref.object.sha !== draft.target_commitish) {
        throw new Error('Tag does not point to the tested commit.')
      }
      // A note can land on main between the build's final check and tag creation.
      const path = '.github/release/' + tag + '.md'
      const notes = await optional(() => github.rest.repos.getContent({ ...repo, path, ref: 'main' }))
      if (!notes) continue
      if (notes.type !== 'file' || notes.encoding !== 'base64' || typeof notes.content !== 'string') {
        throw new Error('Expected a Markdown file smaller than 1 MB: ' + path)
      }
      const body = Buffer.from(notes.content, 'base64').toString('utf8')
      if (!body.trim()) continue
      const assets = await github.paginate(github.rest.repos.listReleaseAssets, {
        ...repo, release_id: draft.id, per_page: 100,
      })
      verifyAssets(assets)
      await github.rest.repos.updateRelease({ ...repo, release_id: draft.id, body, draft: false })
      core.notice('Published ' + tag)
    } catch (error) {
      failures.push(tag)
      core.error(tag + ': ' + error.message)
    }
  }
  if (failures.length) throw new Error('Publication failed for ' + failures.join(', '))
}

module.exports = { stage, publish }
