import test from 'node:test'
import assert from 'node:assert/strict'
import { upgradeComparison, upgradeProgress, upgradeTargets, versionLabel } from '../src/utils/upgrade.js'

const leader = { id: 'L', version: 'v1.2.0', leader: true }
const follower = { id: 'F', version: 'v1.1.0', leader: false }
const state = { self: leader, latest: 'v1.3.0', available: true, nodes: [follower, leader] }

test('Version check distinguishes current, unavailable and active upgrades', () => {
  assert.equal(versionLabel(state), 'New version v1.3.0')
  assert.match(versionLabel({ ...state, latest: leader.version, available: false }), /Up to date/)
  assert.match(versionLabel({ ...state, latest: '' }), /Check failed/)
  assert.match(versionLabel({ ...state, latest: leader.version }), /Cluster update/)
  const progress = { ...state, job: { target: state.latest, status: 'running' } }
  assert.match(versionLabel(progress), /Upgrading/)
  assert.deepEqual(upgradeTargets(progress, 'cluster'), [])
})

test('Publishing releases show only the installed version and cannot be selected', () => {
  const pending = { ...state, pending: true, latest: '', available: false }
  assert.equal(versionLabel(pending), leader.version)
  assert.deepEqual(upgradeTargets(pending, 'cluster'), [])
  assert.deepEqual(upgradeTargets({ ...state, pending: true }, 'leader'), [])
})

test('Only the leader submits changes and only for the displayed, outdated nodes', () => {
  assert.deepEqual(upgradeTargets(state, 'leader'), [leader])
  assert.deepEqual(upgradeTargets(state, 'cluster'), [follower, leader])
  assert.deepEqual(upgradeTargets({ ...state, latest: leader.version }, 'cluster'), [follower])
  assert.deepEqual(upgradeTargets({ ...state, self: follower }, 'cluster'), [])
})

test('Commit range follows scope and remains stable after followers restart', () => {
  assert.equal(upgradeComparison({ ...state, pending: true }, 'cluster'), null)
  assert.equal(upgradeComparison({ ...state, latest: leader.version }, 'leader'), null)
  const before = upgradeComparison(state, 'cluster')
  assert.notEqual(before.key, upgradeComparison(state, 'leader').key)
  const job = { target: state.latest, scope: 'cluster', nodes: state.nodes, status: 'running' }
  const during = { job, nodes: [{ ...follower, version: state.latest }, leader] }
  assert.deepEqual(upgradeComparison(during, 'leader'), before)
})

test('Download, verification and restart reflect separate observations', () => {
  const job = { status: 'running', index: -1, nodes: state.nodes, message: 'Verifying downloads' }
  const progress = { downloaded: 5 * 1048576, total: 0, verified: 0 }
  const running = { ...state, job, progress }
  const bar = () => upgradeProgress(running)
  assert.equal(bar().segments[0].value, null)
  assert.equal(bar().segments[0].label, '5.0 MiB')
  progress.total = 4 * progress.downloaded
  assert.match(versionLabel(running), /Download 25%/)
  progress.downloaded = progress.total
  progress.verified = 1
  assert.equal(bar().stage, 1)
  assert.equal(bar().segments[1].label, '1/2')
  job.index = 1
  progress.syncing = true
  assert.match(bar().message, /cluster sync/)
  assert.deepEqual(bar().segments.map(s => s.value), [1, 1, 0.5])
  job.status = 'failed'
  assert.equal(bar(), null)
  job.status = 'success'
  assert.deepEqual(bar().segments.map(s => s.value), [1, 1, 1])
})

test('The first restart is not counted as complete, including on older servers', () => {
  const job = { nodes: [leader], status: 'running', index: 0 }
  assert.equal(upgradeProgress({ job }).segments[2].label, '0/1')
  assert.equal(upgradeProgress({ job: { ...job, index: -1 } }).segments[0].value, null)
})
